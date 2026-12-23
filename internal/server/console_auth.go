package server

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"os"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ConsoleSessionTTL bounds one browser session. The console refreshes it
// before expiry. Sessions persist across daemon restarts (only token hashes
// are stored on disk, console-sessions.json in the data dir), so a phone
// that already paired keeps working after the daemon restarts.
// Overridable in tests via SetConsoleSessionTTL (PRD P0-3 acceptance #2).
var ConsoleSessionTTL = 8 * time.Hour

// consoleRotationGrace keeps a rotated-out token valid for a short window so a
// second console tab that still holds the old token never 401s mid-rotation
// (PRD P0-3 acceptance #4: usable for 60s after rotation, 401 after that).
var consoleRotationGrace = 60 * time.Second

// consoleCookieName carries the console session token as an HttpOnly cookie
// (vibe-opt #6). It is additive: the console keeps using the Authorization
// header, but browser WS handshakes and CLI clients (curl -c/-b) can now
// authenticate without putting the token in a URL. SameSite=Strict blocks
// cross-site sends, so cookie-authenticated mutating POSTs stay CSRF-safe.
const consoleCookieName = "agenthub_session"

func setConsoleCookie(w http.ResponseWriter, r *http.Request, token string, expires time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name:     consoleCookieName,
		Value:    token,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		Expires:  expires,
	})
}

func clearConsoleCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     consoleCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		MaxAge:   -1,
	})
}

// SetConsoleSessionTTL overrides the sliding-window TTL (tests / short-TTL
// drills). Values below 30s are ignored so production never inherits a
// degenerate window.
func SetConsoleSessionTTL(d time.Duration) {
	if d >= 30*time.Second {
		ConsoleSessionTTL = d
	}
}

// SetConsoleRotationGrace overrides the post-rotation grace window (tests).
func SetConsoleRotationGrace(d time.Duration) {
	if d >= time.Second {
		consoleRotationGrace = d
	}
}

type consoleSession struct {
	Expires  time.Time
	Absolute time.Time
	// Retired marks a token superseded by rotation: it stays valid until
	// Expires (the grace window) but the sliding window no longer extends it.
	Retired bool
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

// sessionRecord is the on-disk form of a console session. Only the SHA-256
// hash of the token is ever written; the plaintext token never touches disk.
type sessionRecord struct {
	Expires  time.Time `json:"expires"`
	Absolute time.Time `json:"absolute"`
	Retired  bool      `json:"retired,omitempty"`
}

type sessionsFileRecord struct {
	Sessions map[string]sessionRecord `json:"sessions"`
}

// loadConsoleSessionsLocked hydrates persisted sessions at startup. A
// missing or corrupt file is not an error — the daemon just starts with no
// sessions and pairs fresh. Expired entries are dropped, not resurrected.
func (s *Server) loadConsoleSessionsLocked() {
	if s.sessionsFile == "" {
		return
	}
	raw, err := os.ReadFile(s.sessionsFile)
	if err != nil {
		return
	}
	var rec sessionsFileRecord
	if json.Unmarshal(raw, &rec) != nil || rec.Sessions == nil {
		return
	}
	now := time.Now()
	for h, r := range rec.Sessions {
		if now.After(r.Expires) || now.After(r.Absolute) {
			continue
		}
		s.consoleSessions[h] = &consoleSession{Expires: r.Expires, Absolute: r.Absolute, Retired: r.Retired}
	}
}

// persistConsoleSessionsLocked atomically rewrites the session file after any
// mutation (login, pair, refresh, logout, expiry). Write failures are silent:
// a lost session file costs one re-pair, never data.
func (s *Server) persistConsoleSessionsLocked() {
	if s.sessionsFile == "" {
		return
	}
	rec := sessionsFileRecord{Sessions: make(map[string]sessionRecord, len(s.consoleSessions))}
	for h, sess := range s.consoleSessions {
		rec.Sessions[h] = sessionRecord{Expires: sess.Expires, Absolute: sess.Absolute, Retired: sess.Retired}
	}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return
	}
	tmp := s.sessionsFile + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return
	}
	_ = os.Rename(tmp, s.sessionsFile)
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

// SetDevMode makes the bootstrap code reusable instead of one-time (vibe-opt
// #3). Dev builds print it on every start and automation may sign in more than
// once; production keeps the burn-after-first-use behaviour.
func (s *Server) SetDevMode(on bool) {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	s.devMode = on
}

// DevMode reports whether the bootstrap code is reusable.
func (s *Server) DevMode() bool {
	s.authMu.Lock()
	defer s.authMu.Unlock()
	return s.devMode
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
	if !s.devMode {
		s.bootstrapCode = ""
		s.bootstrapHash = ""
	}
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
	s.persistConsoleSessionsLocked()
	s.authMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	setConsoleCookie(w, r, token, now.Add(ConsoleSessionTTL))
	writeJSON(w, http.StatusOK, map[string]any{
		"token":     token,
		"expiresAt": now.Add(ConsoleSessionTTL).UTC().Format(time.RFC3339),
	})
}

// handleConsoleRefresh rotates a browser session token. A valid daemon token
// can also mint a browser session for CLI-assisted login. The rotated-out
// token stays valid for consoleRotationGrace so other open tabs finish their
// in-flight requests before the 401 lands (PRD P0-3 acceptance #4).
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
	now := time.Now()
	if old != nil {
		// Retire (do not delete): keep validating for the grace window.
		grace := now.Add(consoleRotationGrace)
		if old.Absolute.Before(grace) {
			grace = old.Absolute
		}
		old.Expires = grace
		old.Retired = true
	}
	fresh, err := randomToken(32)
	if err != nil {
		if old != nil {
			// Undo the retirement so the caller keeps its full sliding window.
			old.Expires = now.Add(ConsoleSessionTTL)
			old.Retired = false
		}
		s.authMu.Unlock()
		writeError(w, http.StatusInternalServerError, "could not refresh session")
		return
	}
	absolute := now.Add(24 * time.Hour)
	if old != nil && old.Absolute.Before(absolute) {
		absolute = old.Absolute
	}
	s.consoleSessions[hashToken(fresh)] = &consoleSession{
		Expires:  now.Add(ConsoleSessionTTL),
		Absolute: absolute,
	}
	s.persistConsoleSessionsLocked()
	s.authMu.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	setConsoleCookie(w, r, fresh, now.Add(ConsoleSessionTTL))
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
		s.persistConsoleSessionsLocked()
		s.authMu.Unlock()
	}
	clearConsoleCookie(w, r)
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
		s.persistConsoleSessionsLocked()
		return false
	}
	// Sliding window, bounded by Absolute. Retired (rotated-out) tokens only
	// coast on their grace window — reuse must not extend them.
	if !sess.Retired {
		sess.Expires = now.Add(ConsoleSessionTTL)
	}
	return true
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
