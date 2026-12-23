package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Phone thin-client pairing (P1):
//   - stable hubID in <data>/identity.json (survives restart / instance switch)
//   - long-lived pairing secret, SHA-256 persisted in <data>/pairing.json
//     (survives restart; rotated only on explicit rebind)
//   - POST /api/auth/pair exchanges the secret for a normal consoleSession
//     token, reusing console_auth.go so every protected route + WS accept it.
//
// The plaintext secret lives only in memory / the QR handed to the operator;
// the file never contains a reversible credential.

const (
	identityFile = "identity.json"
	pairingFile  = "pairing.json"
)

type identityRecord struct {
	HubID string `json:"hubID"`
}

type pairingRecord struct {
	Hash            string `json:"hash"`
	CreatedAt       string `json:"createdAt"`
	BoundLabel      string `json:"boundLabel,omitempty"`
	LastRotatedHash string `json:"lastRotatedHash,omitempty"`
}

func randomHex(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return hex.EncodeToString(buf), nil
}

// loadOrCreateIdentity returns the daemon's stable UUIDv4 hubID.
func loadOrCreateIdentity(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	path := filepath.Join(dir, identityFile)
	if raw, err := os.ReadFile(path); err == nil {
		var rec identityRecord
		if json.Unmarshal(raw, &rec) == nil && validHubID(rec.HubID) {
			return rec.HubID, nil
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	id := fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
	raw, _ := json.Marshal(identityRecord{HubID: id})
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		return "", err
	}
	return id, nil
}

func validHubID(id string) bool {
	return len(id) == 36 && strings.Count(id, "-") == 4
}

// rotatePairingSecret mints a fresh secret, persists only its hash, returns
// the plaintext once (for QR / rebind response).
func rotatePairingSecret(dir string) (string, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	secret, err := randomHex(24) // 192 bits
	if err != nil {
		return "", err
	}
	// Persist the rotated-away hash so a restart keeps serving code="rebound"
	// to already-paired phones (in-memory lastRotatedHash alone dies with the
	// process — V4: post-rebind restart degraded the hint to
	// invalid_pairing_secret and the phone retried silently forever).
	oldHash := readPairingHash(dir)
	rec := pairingRecord{
		Hash:            hashToken(secret),
		CreatedAt:       time.Now().UTC().Format(time.RFC3339),
		LastRotatedHash: oldHash,
	}
	raw, _ := json.Marshal(rec)
	if err := os.WriteFile(filepath.Join(dir, pairingFile), raw, 0o600); err != nil {
		return "", err
	}
	return secret, nil
}

func verifyPairingSecret(dir, secret string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, pairingFile))
	if err != nil {
		return false
	}
	var rec pairingRecord
	if json.Unmarshal(raw, &rec) != nil || rec.Hash == "" {
		return false
	}
	got := hashToken(strings.TrimSpace(secret))
	return subtle.ConstantTimeCompare([]byte(got), []byte(rec.Hash)) == 1
}

func readPairingHash(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, pairingFile))
	if err != nil {
		return ""
	}
	var rec pairingRecord
	if json.Unmarshal(raw, &rec) != nil {
		return ""
	}
	return rec.Hash
}

// SetPairingStore binds the data dir, ensures identity + an initial secret,
// and keeps the plaintext in memory so the QR endpoint can hand it out.
func (s *Server) SetPairingStore(dir string) {
	s.pairingDir = dir
	s.sessionsFile = filepath.Join(dir, "console-sessions.json")
	if id, err := loadOrCreateIdentity(dir); err == nil {
		s.hubID = id
		// #17: agent attributions carry the real instance identity, not "hub".
		SetInstanceID(id)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, pairingFile)); err != nil {
		s.pairingSecret, _ = rotatePairingSecret(dir)
	} else {
		var rec pairingRecord
		if json.Unmarshal(raw, &rec) != nil || rec.Hash == "" {
			s.pairingSecret, _ = rotatePairingSecret(dir)
		}
		// else: restart with only hash on disk — plaintext intentionally gone.
		// Restore the rotated-away hash so rebound detection survives restarts.
		if rec.LastRotatedHash != "" {
			s.lastRotatedHash = rec.LastRotatedHash
		}
	}
	// Phone/browser sessions survive restarts: reload what is still valid.
	s.authMu.Lock()
	s.loadConsoleSessionsLocked()
	s.authMu.Unlock()
}

// HubID reports the stable daemon identity (empty until SetPairingStore).
func (s *Server) HubID() string { return s.hubID }

// SetEntryURLs records the relay/direct entry hints placed in the QR.
func (s *Server) SetEntryURLs(relay, direct string) {
	s.relayEntry, s.directEntry = relay, direct
}

func (s *Server) pairingPayload(secret string, r *http.Request) map[string]any {
	return map[string]any{
		"hubID":  s.hubID,
		"secret": secret,
		"v":      1,
		"entry": map[string]any{
			"relay":  s.relayEntry,
			"direct": s.directEntryHint(r),
		},
		"issuedAt": time.Now().UTC().Format(time.RFC3339),
	}
}

// N-1: the direct entry is derived from the listen address, so a daemon bound
// to 0.0.0.0 hands the phone an unusable "http://0.0.0.0:8799/" QR. In that
// case fall back to the Host the console actually used to reach us.
func (s *Server) directEntryHint(r *http.Request) string {
	direct := s.directEntry
	if direct == "" || r == nil {
		return direct
	}
	u, err := url.Parse(direct)
	if err != nil {
		return direct
	}
	host := u.Hostname()
	if host != "0.0.0.0" && host != "::" {
		return direct
	}
	if r.Host == "" {
		return direct
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if p := r.Header.Get("X-Forwarded-Proto"); p == "http" || p == "https" {
		scheme = p
	}
	return scheme + "://" + r.Host + "/"
}

// handlePairingQR returns everything the phone needs in one scan.
// Bearer-protected: only an operator with console access can obtain a binding
// credential. On a fresh daemon (or after restart, when only the hash exists)
// it mints a usable secret so the QR is always actionable.
func (s *Server) handlePairingQR(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.pairingDir == "" {
		writeError(w, http.StatusServiceUnavailable, "pairing store not configured")
		return
	}
	secret := s.pairingSecret
	if secret == "" {
		// Restart case: only the hash survived, the old plaintext is gone, so
		// minting a fresh secret is the only way to keep the QR actionable.
		// That rotation invalidates already-paired phones — record the old
		// hash as a rebind so their reconnecting pair attempts get
		// code="rebound" (→「请重新扫码」) instead of a silent
		// invalid_pairing_secret retry loop.
		oldHash := readPairingHash(s.pairingDir)
		secret, _ = rotatePairingSecret(s.pairingDir)
		s.authMu.Lock()
		s.lastRotatedHash = oldHash
		s.pairingSecret = secret
		s.authMu.Unlock()
	}
	writeJSON(w, http.StatusOK, s.pairingPayload(secret, r))
}

// handleRebind rotates the secret; old devices get 401 code=rebound.
func (s *Server) handleRebind(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}
	if s.pairingDir == "" {
		writeError(w, http.StatusServiceUnavailable, "pairing store not configured")
		return
	}
	oldHash := readPairingHash(s.pairingDir)
	secret, err := rotatePairingSecret(s.pairingDir)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not rotate pairing secret")
		return
	}
	s.authMu.Lock()
	s.lastRotatedHash = oldHash
	s.pairingSecret = secret
	s.authMu.Unlock()
	writeJSON(w, http.StatusOK, s.pairingPayload(secret, r))
}

// handlePair exchanges a long-lived pairing secret for a consoleSession token.
// Unlike handleConsoleLogin the secret is NOT burned: a phone reconnecting
// after a daemon restart pairs again with the same secret.
func (s *Server) handlePair(w http.ResponseWriter, r *http.Request) {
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
		Secret string `json:"secret"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&body); err != nil {
		s.authMu.Unlock()
		writeError(w, http.StatusBadRequest, "invalid pair request")
		return
	}
	secret := strings.TrimSpace(body.Secret)
	if s.pairingDir == "" || !verifyPairingSecret(s.pairingDir, secret) {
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
		// Distinguish a rotated-away secret so the phone can say "rebound"
		// instead of retrying forever.
		code := "invalid_pairing_secret"
		if s.lastRotatedHash != "" && hashToken(secret) == s.lastRotatedHash {
			code = "rebound"
		}
		s.authMu.Unlock()
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid pairing secret", "code": code})
		return
	}
	delete(s.authThrottles, key)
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
		"hubID":     s.hubID,
	})
}
