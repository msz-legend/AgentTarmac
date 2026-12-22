package server

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// bindSessionStore points the server at a data dir and loads any persisted
// sessions, exactly as the daemon startup sequence does.
func bindSessionStore(t *testing.T, srv *Server, dir string) {
	t.Helper()
	srv.SetPairingStore(dir)
}

func getAuthed(t *testing.T, url, token string) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// TestConsoleSessionsSurviveRestart covers acceptance A1: a browser/phone
// session token minted before a daemon restart still authenticates after the
// restart, and the file on disk never contains the plaintext token.
func TestConsoleSessionsSurviveRestart(t *testing.T) {
	ts, srv := newConsoleAuthTestServer(t)
	dir := t.TempDir()
	bindSessionStore(t, srv, dir)
	srv.SetBootstrapCode("1111-2222")

	_, body := postAuthJSON(t, ts.URL+"/api/auth/session", map[string]string{"code": "1111-2222"}, "")
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &login); err != nil || login.Token == "" {
		t.Fatalf("login: err=%v body=%s", err, body)
	}

	// Simulate the restart: wipe in-memory sessions, reload from disk the way
	// SetPairingStore does at boot.
	srv.authMu.Lock()
	srv.consoleSessions = make(map[string]*consoleSession)
	srv.authMu.Unlock()
	bindSessionStore(t, srv, dir)

	resp := getAuthed(t, ts.URL+"/api/sessions", login.Token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("session token after restart: got %d, want 200", resp.StatusCode)
	}

	// The persisted file must hold only token hashes.
	raw, err := os.ReadFile(filepath.Join(dir, "console-sessions.json"))
	if err != nil {
		t.Fatalf("read sessions file: %v", err)
	}
	if len(raw) > 0 && bytes.Contains(raw, []byte(login.Token)) {
		t.Fatal("plaintext token leaked to disk")
	}
}

// TestConsoleSessionsCorruptFile covers acceptance A3: a corrupt session file
// must not break startup — sessions start empty and a fresh pair works.
func TestConsoleSessionsCorruptFile(t *testing.T) {
	ts, srv := newConsoleAuthTestServer(t)
	dir := t.TempDir()
	bindSessionStore(t, srv, dir)
	srv.SetBootstrapCode("3333-4444")

	_, body := postAuthJSON(t, ts.URL+"/api/auth/session", map[string]string{"code": "3333-4444"}, "")
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &login); err != nil || login.Token == "" {
		t.Fatalf("login: err=%v body=%s", err, body)
	}

	if err := os.WriteFile(filepath.Join(dir, "console-sessions.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatalf("write corrupt file: %v", err)
	}
	srv.authMu.Lock()
	srv.consoleSessions = make(map[string]*consoleSession)
	srv.authMu.Unlock()
	bindSessionStore(t, srv, dir) // must not panic or fail

	resp := getAuthed(t, ts.URL+"/api/sessions", login.Token)
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("token after corrupt file: got %d, want 401", resp.StatusCode)
	}
}

// TestConsoleSessionsExpiredNotResurrected guards the load path: entries that
// expired while the daemon was down must be dropped at load time.
func TestConsoleSessionsExpiredNotResurrected(t *testing.T) {
	ts, srv := newConsoleAuthTestServer(t)
	dir := t.TempDir()
	bindSessionStore(t, srv, dir)

	hash := hashToken("stale-token")
	writeSessionsFile(t, dir, map[string]sessionRecord{
		hash: {Expires: time.Now().Add(-time.Minute), Absolute: time.Now().Add(time.Hour)},
	})

	srv.authMu.Lock()
	srv.consoleSessions = make(map[string]*consoleSession)
	srv.authMu.Unlock()
	bindSessionStore(t, srv, dir)

	resp := getAuthed(t, ts.URL+"/api/sessions", "stale-token")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expired session resurrected: got %d, want 401", resp.StatusCode)
	}
}

func writeSessionsFile(t *testing.T, dir string, sessions map[string]sessionRecord) {
	t.Helper()
	rec := sessionsFileRecord{Sessions: sessions}
	raw, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "console-sessions.json"), raw, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
}
