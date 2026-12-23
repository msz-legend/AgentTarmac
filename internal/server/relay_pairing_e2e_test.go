package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/relay"
)

// #21: the whole phone path without a phone or a browser: the daemon dials a
// real relay, the "phone" fetches the QR through it, pairs, uses the session
// token, rebinds, and the old secret is then rejected as rebound.
func TestRelayPairingEndToEnd(t *testing.T) {
	db, err := acpclient.InitDB(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	srv := NewServer("127.0.0.1:0", NewBridge(nil), acpclient.NewStore(db), testToken, nil)
	srv.SetPairingStore(t.TempDir())
	hubID := srv.HubID()
	if hubID == "" {
		t.Fatal("hubID empty")
	}
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// A real relay, and the daemon dialing OUT to it like `agenthubd -relay`.
	relayHTTP := httptest.NewServer(relay.New("relay-token", nil).Handler())
	defer relayHTTP.Close()
	relayWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/relay/hub/" + hubID + "?token=relay-token"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dialer := &relay.Dialer{
		RelayURL:  relayWS,
		LocalAddr: strings.TrimPrefix(ts.URL, "http://"),
		Handler:   srv.Handler(),
	}
	go func() { _ = dialer.Run(ctx) }()

	phone := relayHTTP.URL + "/" + hubID
	do := func(method, path, token, body string) (*http.Response, map[string]any) {
		t.Helper()
		var rd *strings.Reader
		if body != "" {
			rd = strings.NewReader(body)
		} else {
			rd = strings.NewReader("")
		}
		req, err := http.NewRequest(method, phone+path, rd)
		if err != nil {
			t.Fatalf("new request: %v", err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("%s %s through relay: %v", method, path, err)
		}
		defer resp.Body.Close()
		var m map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&m)
		return resp, m
	}

	// Wait for the hub link to register (the relay forwards once the dialer
	// is connected), then read the QR exactly as a phone would.
	var qr map[string]any
	deadline := time.Now().Add(5 * time.Second)
	for {
		resp, m := do("GET", "/api/pairing/qr", testToken, "")
		if resp.StatusCode == http.StatusOK {
			qr = m
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("relay never forwarded to the daemon (last status %d)", resp.StatusCode)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if qr["hubID"] != hubID {
		t.Fatalf("QR hubID = %v, want %q", qr["hubID"], hubID)
	}
	secret, _ := qr["secret"].(string)
	if secret == "" {
		t.Fatal("QR carries no secret")
	}

	// Pair through the relay.
	resp, pair := do("POST", "/api/auth/pair", "", `{"secret":"`+secret+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("pair = %d %v", resp.StatusCode, pair)
	}
	sessionToken, _ := pair["token"].(string)
	if sessionToken == "" {
		t.Fatalf("pair returned no token: %v", pair)
	}

	// The session token works through the relay.
	if resp, _ := do("GET", "/api/agents", sessionToken, ""); resp.StatusCode != http.StatusOK {
		t.Fatalf("paired session through relay = %d", resp.StatusCode)
	}

	// Rebind: new secret; the old one is reported as rebound.
	resp, rebound := do("POST", "/api/pairing/rebind", sessionToken, `{"reason":"e2e"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rebind = %d %v", resp.StatusCode, rebound)
	}
	newSecret, _ := rebound["secret"].(string)
	if newSecret == "" || newSecret == secret {
		t.Fatalf("rebind secret = %q (old %q)", newSecret, secret)
	}
	resp, old := do("POST", "/api/auth/pair", "", `{"secret":"`+secret+`"}`)
	if resp.StatusCode != http.StatusUnauthorized || old["code"] != "rebound" {
		t.Fatalf("old secret after rebind = %d %v, want 401 rebound", resp.StatusCode, old)
	}
	resp, _ = do("POST", "/api/auth/pair", "", `{"secret":"`+newSecret+`"}`)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("new secret pair = %d", resp.StatusCode)
	}
}
