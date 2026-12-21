package server

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
)

func newConsoleAuthTestServer(t *testing.T) (*httptest.Server, *Server) {
	t.Helper()
	db, err := acpclient.InitDB(t.TempDir() + "/auth.db")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	store := acpclient.NewStore(db)
	bridge := NewBridge(nil)
	srv := NewServer("127.0.0.1:0", bridge, store, testToken, nil)
	adapter, err := acpclient.NewClaudeCodeAdapter(store, srv)
	if err != nil {
		t.Fatalf("adapter: %v", err)
	}
	if err := bridge.Register(adapter); err != nil {
		t.Fatalf("register: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, srv
}

func postAuthJSON(t *testing.T, url string, body any, token string) (*http.Response, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	data, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(data)
}

func TestConsoleLoginRotatesAndRevokes(t *testing.T) {
	ts, srv := newConsoleAuthTestServer(t)
	srv.SetBootstrapCode("agenthub-e2e-code")

	// No bearer token: protected APIs reject the anonymous browser.
	resp, _ := http.Get(ts.URL + "/api/events")
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("anonymous /api/events = %d, want 401", resp.StatusCode)
	}

	// Wrong code is rejected and the long-lived daemon token never appears.
	resp, body := postAuthJSON(t, ts.URL+"/api/auth/session", map[string]any{"code": "wrong"}, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("bad bootstrap = %d, want 401", resp.StatusCode)
	}
	if strings.Contains(body, testToken) {
		t.Fatal("login response leaked daemon token")
	}

	// One-time exchange.
	resp, body = postAuthJSON(t, ts.URL+"/api/auth/session", map[string]any{"code": "agenthub-e2e-code"}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login = %d body=%s", resp.StatusCode, body)
	}
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &login); err != nil || login.Token == "" {
		t.Fatalf("login body=%s err=%v", body, err)
	}
	if login.Token == testToken {
		t.Fatal("browser token equals daemon token")
	}

	req, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("browser session /api/events = %d, want 200", resp.StatusCode)
	}

	// Bootstrap code is burned.
	resp, _ = postAuthJSON(t, ts.URL+"/api/auth/session", map[string]any{"code": "agenthub-e2e-code"}, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("replayed bootstrap = %d, want 401", resp.StatusCode)
	}

	// Rotation issues a fresh token; the rotated-out token coasts on the 60s
	// grace window (PRD P0-3) so an open second tab does not 401 mid-rotation.
	resp, body = postAuthJSON(t, ts.URL+"/api/auth/refresh", map[string]any{}, login.Token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh = %d body=%s", resp.StatusCode, body)
	}
	var refreshed struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &refreshed); err != nil || refreshed.Token == "" || refreshed.Token == login.Token {
		t.Fatalf("refresh body=%s err=%v", body, err)
	}
	req, _ = http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+login.Token)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("grace token rejected inside rotation grace: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+refreshed.Token)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("fresh token /api/events = %d", resp.StatusCode)
	}

	// Logout revokes the browser session, daemon token remains valid.
	resp, _ = postAuthJSON(t, ts.URL+"/api/auth/logout", map[string]any{}, refreshed.Token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("logout = %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+refreshed.Token)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("logged-out token still works: %d", resp.StatusCode)
	}
	req, _ = http.NewRequest("GET", ts.URL+"/api/events", nil)
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, _ = http.DefaultClient.Do(req)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("daemon token stopped working: %d", resp.StatusCode)
	}
}

// TestConsoleRefreshGraceWindow pins the P0-3 acceptance: a rotated-out token
// works inside the grace window and 401s once it elapses.
func TestConsoleRefreshGraceWindow(t *testing.T) {
	SetConsoleRotationGrace(2 * time.Second)
	t.Cleanup(func() { SetConsoleRotationGrace(60 * time.Second) })

	ts, srv := newConsoleAuthTestServer(t)
	srv.SetBootstrapCode("agenthub-e2e-grace")

	resp, body := postAuthJSON(t, ts.URL+"/api/auth/session", map[string]any{"code": "agenthub-e2e-grace"}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login = %d body=%s", resp.StatusCode, body)
	}
	var login struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &login); err != nil || login.Token == "" {
		t.Fatalf("login body=%s err=%v", body, err)
	}

	resp, body = postAuthJSON(t, ts.URL+"/api/auth/refresh", map[string]any{}, login.Token)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("refresh = %d body=%s", resp.StatusCode, body)
	}
	var refreshed struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal([]byte(body), &refreshed); err != nil || refreshed.Token == "" {
		t.Fatalf("refresh body=%s err=%v", body, err)
	}

	// Inside grace: the old tab keeps working.
	get := func(tok string) int {
		req, _ := http.NewRequest("GET", ts.URL+"/api/events", nil)
		req.Header.Set("Authorization", "Bearer "+tok)
		r, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("get: %v", err)
		}
		r.Body.Close()
		return r.StatusCode
	}
	if code := get(login.Token); code != http.StatusOK {
		t.Fatalf("old token inside grace = %d, want 200", code)
	}
	time.Sleep(2100 * time.Millisecond)
	// Outside grace: 401, and reuse must not have extended the window.
	if code := get(login.Token); code != http.StatusUnauthorized {
		t.Fatalf("old token after grace = %d, want 401", code)
	}
	if code := get(refreshed.Token); code != http.StatusOK {
		t.Fatalf("fresh token after grace = %d, want 200", code)
	}
}

func TestConsoleLoginThrottlesFailures(t *testing.T) {
	ts, srv := newConsoleAuthTestServer(t)
	srv.SetBootstrapCode("agenthub-e2e-throttle")
	for i := 0; i < 5; i++ {
		resp, _ := postAuthJSON(t, ts.URL+"/api/auth/session", map[string]any{"code": "wrong"}, "")
		resp.Body.Close()
	}
	resp, body := postAuthJSON(t, ts.URL+"/api/auth/session", map[string]any{"code": "agenthub-e2e-throttle"}, "")
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("throttled login = %d, want 429", resp.StatusCode)
	}
	retryAfter := resp.Header.Get("Retry-After")
	seconds, err := strconv.Atoi(retryAfter)
	if err != nil || seconds < 1 || seconds > 900 {
		t.Fatalf("Retry-After = %q, want 1..900 seconds", retryAfter)
	}
	var out struct {
		Code    string `json:"code"`
		Retry   int    `json:"retry_after_seconds"`
		Message string `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("throttle body %s: %v", body, err)
	}
	if out.Code != "login_throttled" || out.Retry != seconds || out.Message == "" {
		t.Fatalf("throttle body = %s", body)
	}
}
