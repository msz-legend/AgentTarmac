package server

// Tests for the vibe-coding optimization batch (docs/optimization-tracker.md):
// #16 empty collections serialize as [], #18 auth errors carry a hint, #19
// rebind honours Idempotency-Key, #2 build identity, #3 reusable dev code.

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"testing"

	"github.com/agenttarmac/agenttarmac/internal/buildinfo"
)

// #6: the session also rides an HttpOnly cookie, so a browser WS handshake or a
// CLI client (curl -c/-b) authenticates without the token in a URL.
func TestCookieSessionAuth(t *testing.T) {
	ts, srv := newConsoleAuthTestServer(t)
	srv.SetBootstrapCode("cookie-code")

	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar}
	raw, _ := json.Marshal(map[string]any{"code": "cookie-code"})
	resp, err := client.Post(ts.URL+"/api/auth/session", "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("login = %d", resp.StatusCode)
	}
	u, _ := url.Parse(ts.URL)
	if len(jar.Cookies(u)) == 0 {
		t.Fatal("login set no cookie")
	}

	// Cookie only: no Authorization header.
	resp, err = client.Get(ts.URL + "/api/sessions")
	if err != nil {
		t.Fatalf("cookie get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("cookie-authenticated /api/sessions = %d, want 200", resp.StatusCode)
	}

	// Logout revokes the session and clears the cookie.
	req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/auth/logout", nil)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatalf("logout: %v", err)
	}
	resp.Body.Close()
	resp, err = client.Get(ts.URL + "/api/sessions")
	if err != nil {
		t.Fatalf("post-logout get: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("after logout = %d, want 401", resp.StatusCode)
	}
}

func getJSONMap(t *testing.T, url, token string) (int, map[string]any) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out
}

// #16: an empty task ledger must be [] so clients can iterate without a nil check.
func TestTaskListEmptyIsArray(t *testing.T) {
	ts, _ := newConsoleAuthTestServer(t)
	status, body := getJSONMap(t, ts.URL+"/api/tasks", testToken)
	if status != http.StatusOK {
		t.Fatalf("/api/tasks = %d", status)
	}
	tasks, ok := body["tasks"].([]any)
	if !ok || len(tasks) != 0 {
		t.Fatalf("tasks = %#v, want []", body["tasks"])
	}
}

// #18: unauthenticated errors explain themselves with a stable code + hint.
func TestAuthErrorCarriesHint(t *testing.T) {
	ts, _ := newConsoleAuthTestServer(t)
	status, body := getJSONMap(t, ts.URL+"/api/sessions", "")
	if status != http.StatusUnauthorized {
		t.Fatalf("anonymous = %d, want 401", status)
	}
	if body["code"] != "auth_missing" || body["hint"] == nil || body["hint"] == "" {
		t.Fatalf("401 body = %#v, want code=auth_missing + hint", body)
	}
}

// #2: /healthz reports the build identity so a phone shell can tell builds apart.
func TestHealthzReportsBuildIdentity(t *testing.T) {
	ts, _ := newConsoleAuthTestServer(t)
	status, body := getJSONMap(t, ts.URL+"/healthz", "")
	if status != http.StatusOK {
		t.Fatalf("/healthz = %d", status)
	}
	for _, k := range []string{"version", "commit", "buildTime", "dirty"} {
		if _, ok := body[k]; !ok {
			t.Fatalf("/healthz missing %q: %#v", k, body)
		}
	}
	if body["version"] != Version || body["version"] != buildinfo.Version {
		t.Fatalf("version = %v, want %s", body["version"], buildinfo.Version)
	}
}

// #3: dev mode keeps the bootstrap code usable; production burns it.
func TestDevModeBootstrapReusable(t *testing.T) {
	ts, srv := newConsoleAuthTestServer(t)
	srv.SetBootstrapCode("dev-code")
	srv.SetDevMode(true)
	for i := 0; i < 2; i++ {
		resp, body := postAuthJSON(t, ts.URL+"/api/auth/session", map[string]any{"code": "dev-code"}, "")
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("dev login #%d = %d body=%s", i+1, resp.StatusCode, body)
		}
	}
	// Production behaviour is unchanged: the second exchange fails.
	ts2, srv2 := newConsoleAuthTestServer(t)
	srv2.SetBootstrapCode("prod-code")
	resp, _ := postAuthJSON(t, ts2.URL+"/api/auth/session", map[string]any{"code": "prod-code"}, "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("prod login = %d", resp.StatusCode)
	}
	resp, _ = postAuthJSON(t, ts2.URL+"/api/auth/session", map[string]any{"code": "prod-code"}, "")
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("prod second login = %d, want 401", resp.StatusCode)
	}
}

// #19: a retried rebind with the same Idempotency-Key must not rotate twice.
func TestRebindIdempotent(t *testing.T) {
	ts, srv := newConsoleAuthTestServer(t)
	srv.SetPairingStore(t.TempDir())

	do := func(key string) string {
		req, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/pairing/rebind", nil)
		req.Header.Set("Authorization", "Bearer "+testToken)
		if key != "" {
			req.Header.Set("Idempotency-Key", key)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("rebind: %v", err)
		}
		defer resp.Body.Close()
		var body struct {
			Secret string `json:"secret"`
		}
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("rebind = %d body=%s", resp.StatusCode, raw)
		}
		_ = json.Unmarshal(raw, &body)
		if body.Secret == "" {
			t.Fatalf("rebind returned no secret: %s", raw)
		}
		return body.Secret
	}

	first := do("retry-key-1")
	second := do("retry-key-1")
	if first != second {
		t.Fatalf("idempotent rebind rotated twice: %s != %s", first, second)
	}
	if third := do("retry-key-2"); third == second {
		t.Fatal("a new Idempotency-Key must rotate again")
	}
}
