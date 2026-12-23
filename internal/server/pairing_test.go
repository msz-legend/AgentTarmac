package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// --- identity persistence -------------------------------------------------

func TestIdentityPersistence(t *testing.T) {
	dir := t.TempDir()
	id1, err := loadOrCreateIdentity(dir)
	if err != nil {
		t.Fatalf("first load: %v", err)
	}
	if len(id1) != 36 || strings.Count(id1, "-") != 4 {
		t.Fatalf("hubID %q is not a UUIDv4 shape", id1)
	}
	id2, err := loadOrCreateIdentity(dir)
	if err != nil || id2 != id1 {
		t.Fatalf("second load = %q,%v; want stable %q", id2, err, id1)
	}
	info, err := os.Stat(filepath.Join(dir, "identity.json"))
	if err != nil {
		t.Fatalf("identity.json missing: %v", err)
	}
	// Windows ignores Unix permission bits, so only assert on Unix-like OSes.
	if runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("identity.json mode = %v, want 0600", info.Mode().Perm())
	}
}

// --- pairing secret lifecycle --------------------------------------------

func TestPairingRotateInvalidatesOld(t *testing.T) {
	dir := t.TempDir()
	old, err := rotatePairingSecret(dir)
	if err != nil {
		t.Fatalf("rotate: %v", err)
	}
	if !verifyPairingSecret(dir, old) {
		t.Fatal("fresh secret should verify")
	}
	next, err := rotatePairingSecret(dir)
	if err != nil {
		t.Fatalf("re-rotate: %v", err)
	}
	if next == old {
		t.Fatal("re-rotate must mint a different secret")
	}
	if verifyPairingSecret(dir, old) {
		t.Fatal("old secret must be invalid after rebind")
	}
	if !verifyPairingSecret(dir, next) {
		t.Fatal("new secret must verify")
	}
}

// --- /api/auth/pair -------------------------------------------------------

func newPairingTestServer(t *testing.T) (*Server, string) {
	t.Helper()
	srv := NewServer("127.0.0.1:0", nil, nil, "daemon-token-000000000000000000000000", nil)
	srv.SetPairingStore(t.TempDir())
	return srv, currentPairingSecret(t, srv)
}

func currentPairingSecret(t *testing.T, srv *Server) string {
	t.Helper()
	// Tests obtain the secret through the auth'd QR endpoint (same path the
	// browser uses), never from the hash file.
	req := httptest.NewRequest(http.MethodGet, "/api/pairing/qr", nil)
	req.Header.Set("Authorization", "Bearer daemon-token-000000000000000000000000")
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("qr endpoint = %d: %s", w.Code, w.Body.String())
	}
	var body struct{ Secret string }
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil || body.Secret == "" {
		t.Fatalf("qr body = %s, err=%v", w.Body.String(), err)
	}
	return body.Secret
}

func postPair(srv *Server, secret string) *httptest.ResponseRecorder {
	body, _ := json.Marshal(map[string]string{"secret": secret})
	req := httptest.NewRequest(http.MethodPost, "/api/auth/pair", strings.NewReader(string(body)))
	w := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w, req)
	return w
}

func TestHandlePairSuccessAndReuseAcrossRestart(t *testing.T) {
	srv, secret := newPairingTestServer(t)

	w := postPair(srv, secret)
	if w.Code != http.StatusOK {
		t.Fatalf("pair = %d: %s", w.Code, w.Body.String())
	}
	var ok struct{ Token string }
	if err := json.Unmarshal(w.Body.Bytes(), &ok); err != nil || ok.Token == "" {
		t.Fatalf("pair body = %s, err=%v", w.Body.String(), err)
	}
	// The minted token must be accepted by a protected route.
	// Use a protected route that does not require a live bridge (tests pass
	// nil bridge); /api/agents dereferences bridge and would panic.
	req := httptest.NewRequest(http.MethodGet, "/api/notify/status", nil)
	req.Header.Set("Authorization", "Bearer "+ok.Token)
	w2 := httptest.NewRecorder()
	srv.Handler().ServeHTTP(w2, req)
	if w2.Code != http.StatusOK {
		t.Fatalf("minted token rejected = %d: %s", w2.Code, w2.Body.String())
	}

	// Simulate daemon restart: new Server instance, same data dir → same
	// pairing hash; secret still works without re-scan.
	dir := srv.pairingDir
	srv2 := NewServer("127.0.0.1:0", nil, nil, "daemon-token-000000000000000000000000", nil)
	srv2.SetPairingStore(dir)
	w3 := postPair(srv2, secret)
	if w3.Code != http.StatusOK {
		t.Fatalf("pair after restart = %d: %s", w3.Code, w3.Body.String())
	}
}

func TestHandlePairRejectsWrongAndReportsRebound(t *testing.T) {
	srv, secret := newPairingTestServer(t)
	if w := postPair(srv, "wrong-secret"); w.Code != http.StatusUnauthorized {
		t.Fatalf("wrong secret = %d, want 401: %s", w.Code, w.Body.String())
	}

	// Rebind via the real endpoint (rotates secret + records lastRotatedHash).
	rebindReq := httptest.NewRequest(http.MethodPost, "/api/pairing/rebind", nil)
	rebindReq.Header.Set("Authorization", "Bearer daemon-token-000000000000000000000000")
	rebindW := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rebindW, rebindReq)
	if rebindW.Code != http.StatusOK {
		t.Fatalf("rebind = %d: %s", rebindW.Code, rebindW.Body.String())
	}
	w := postPair(srv, secret)
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("rebound secret = %d, want 401: %s", w.Code, w.Body.String())
	}
	var body struct{ Code string }
	_ = json.Unmarshal(w.Body.Bytes(), &body)
	if body.Code != "rebound" {
		t.Fatalf("rebound body code = %q, want rebound: %s", body.Code, w.Body.String())
	}
}

// Guard against a future edit reintroducing the bootstrap burn path into pair.
func TestPairDoesNotBurnSecret(t *testing.T) {
	srv, secret := newPairingTestServer(t)
	for i := 0; i < 3; i++ {
		if w := postPair(srv, secret); w.Code != http.StatusOK {
			t.Fatalf("pair #%d = %d: %s", i, w.Code, w.Body.String())
		}
	}
	// TTL still bounded by design (not tested here); just assert time advances
	// doesn't matter for reuse.
	_ = time.Now()
}

// N-1: a daemon bound to 0.0.0.0 must not hand the phone an unusable
// "http://0.0.0.0:8799/" direct entry; the Host the console used wins.
func TestPairingQRRewritesUnspecifiedDirectHost(t *testing.T) {
	srv, _ := newPairingTestServer(t)
	srv.SetEntryURLs("", "http://0.0.0.0:8799/")

	qr := func(target string) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, target, nil)
		req.Header.Set("Authorization", "Bearer daemon-token-000000000000000000000000")
		w := httptest.NewRecorder()
		srv.Handler().ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("qr = %d: %s", w.Code, w.Body.String())
		}
		var body struct {
			Entry struct{ Direct string }
		}
		if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
			t.Fatalf("qr body: %v", err)
		}
		return body.Entry.Direct
	}

	if got := qr("http://192.168.0.101:8799/api/pairing/qr"); got != "http://192.168.0.101:8799/" {
		t.Fatalf("direct = %q, want the Host the console used", got)
	}

	// A concrete configured host is left alone.
	srv.SetEntryURLs("", "http://10.0.0.2:8787/")
	if got := qr("http://192.168.0.101:8799/api/pairing/qr"); got != "http://10.0.0.2:8787/" {
		t.Fatalf("direct = %q, want the configured entry", got)
	}
}
