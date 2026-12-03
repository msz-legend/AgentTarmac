package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ConsoleSessionTTL bounds one browser session. The console refreshes it
// before expiry; a daemon restart invalidates all sessions by design.
const ConsoleSessionTTL = 8 * time.Hour

type consoleSession struct {
	Expires  time.Time
	Absolute time.Time
}

type authThrottle struct {
	Failures int
	Until    time.Time
}

func (s *Server) initConsoleAuth(bootstrap string) {
	s.bootstrapCode = bootstrap
	s.bootstrapHash = hashToken(bootstrap)
	s.consoleSessions = make(map[string]*consoleSession)
	s.authThrottles = make(map[string]*authThrottle)
}

// SetBootstrapCode lets tests and automation use a known one-time code. The
// daemon still logs the active code so a human operator can log in without a
// separate secret channel.
func (s *Server) SetBootstrapCode(code string) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.bootstrapCode = code
	s.bootstrapHash = hashToken(code)
}

// BootstrapCode returns the active one-time code. It is intentionally exposed
// only in-process for logging and tests; the console never receives it.
func (s *Server) BootstrapCode() string {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	return s.bootstrapCode
}

// writeThrottledLogin gives the console both an HTTP-standard Retry-After and
// a structured body it can turn into a localized countdown instead of a raw
// English error string.
func writeThrottledLogin(w http.ResponseWriter, remaining time.Duration) {
	seconds := int(remaining/time.Second) + 1
	if seconds < 1 {
		seconds = 1
	}
	if seconds > 900 {
		seconds = 900
	}
	w.Header().Set("Retry-After", strconv.Itoa(seconds))
	writeJSON(w, http.StatusTooManyRequests, map[string]any{
		"error":               "too many login attempts; try again later",
		"code":                "login_throttled",
		"retry_after_seconds": seconds,
	})
}

func hashToken(v string) string {
	sum := sha256.Sum256([]byte(v))
	return hex.EncodeToString(sum[:])
}

func randomToken(bytes int) (string, error) {
	buf := make([]byte, bytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// handleConsoleLogin exchanges the one-time bootstrap code for a short-lived
// browser session token. The bootstrap code is burned on first successful use.
func (s *Server) handleConsoleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	key := clientIP(r)
	s.authMu.Lock()
	if th := s.authThrottles[key]; th != nil && time.Now().Before(th.Until) {
		s.authMu.Unlock()
		writeThrottledLogin(w, time.Until(th.Until))
		return
	}
	var body struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		s.authMu.Unlock()
		writeError(w, http.StatusBadRequest, "invalid login request")
		return
	}
	got := hashToken(strings.TrimSpace(body.Code))
	if s.bootstrapHash == "" || subtle.ConstantTimeCompare([]byte(got), []byte(s.bootstrapHash)) != 1 {
		th := s.authThrottles[key]
		if th == nil {
			th = &authThrottle{}
			s.authThrottles[key] = th
		}
		th.Failures++
		if th.Failures >= 5 {
			th.Until = time.Now().Add(15 * time.Minute)
			th.Failures = 0
		}
		s.authMu.Unlock()
		writeError(w, http.StatusUnauthorized, "invalid bootstrap code")
		return
	}
	delete(s.authThrottles, key)
	s.bootstrapCode = ""
	s.bootstrapHash = ""
	token, err := randomToken(32)
	if err != nil {
		s.authMu.Unlock()
		writeError(w, http.StatusInternalServerError, "could not create session")
		return
	}
	now := time.Now()
	s.consoleSessions[hashToken(token)] = &consoleSession{
		Expires:  now.Add(ConsoleSessionTTL),
		Absolute: now.Add(24 * time.Hour),
	}
	s.authMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"token":     token,
		"expiresAt": now.Add(ConsoleSessionTTL).UTC().Format(time.RFC3339),
	})
}

// handleConsoleRefresh rotates a browser session token. A valid daemon token
// can also mint a browser session for CLI-assisted login.
func (s *Server) handleConsoleRefresh(w http.ResponseWriter, r *http.Request) {
	tok := bearerToken(r)
	if tok == "" {
		writeError(w, http.StatusUnauthorized, "missing bearer token")
		return
	}
	s.authMu.Lock()
	old := s.consoleSessions[hashToken(tok)]
	if !s.validTokenLocked(tok) {
		s.authMu.Unlock()
		writeError(w, http.StatusUnauthorized, "invalid bearer token")
		return
	}
	delete(s.consoleSessions, hashToken(tok))
	fresh, err := randomToken(32)
	if err != nil {
		if old != nil {
			s.consoleSessions[hashToken(tok)] = old
		}
		s.authMu.Unlock()
		writeError(w, http.StatusInternalServerError, "could not refresh session")
		return
	}
	now := time.Now()
	absolute := now.Add(24 * time.Hour)
	if old != nil && old.Absolute.Before(absolute) {
		absolute = old.Absolute
	}
	s.consoleSessions[hashToken(fresh)] = &consoleSession{
		Expires:  now.Add(ConsoleSessionTTL),
		Absolute: absolute,
	}
	s.authMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"token":     fresh,
		"expiresAt": now.Add(ConsoleSessionTTL).UTC().Format(time.RFC3339),
	})
}

func (s *Server) handleConsoleLogout(w http.ResponseWriter, r *http.Request) {
	tok := bearerToken(r)
	if tok != "" {
		s.authMu.Lock()
		delete(s.consoleSessions, hashToken(tok))
		s.authMu.Unlock()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) validTokenLocked(tok string) bool {
	if subtle.ConstantTimeCompare([]byte(tok), []byte(s.token)) == 1 {
		return true
	}
	sess := s.consoleSessions[hashToken(tok)]
	if sess == nil {
		return false
	}
	now := time.Now()
	if now.After(sess.Expires) || now.After(sess.Absolute) {
		delete(s.consoleSessions, hashToken(tok))
		return false
	}
	// Sliding window, bounded by Absolute.
	sess.Expires = now.Add(ConsoleSessionTTL)
	return true
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
