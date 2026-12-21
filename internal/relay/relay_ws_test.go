package relay

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// echoHub is a stand-in for the daemon's /ws: it upgrades and echoes every
// text frame, exactly like a real WS event stream would (minus the events).
func echoHub(t *testing.T) *httptest.Server {
	t.Helper()
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws" {
			http.NotFound(w, r)
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		for {
			mt, data, err := c.ReadMessage()
			if err != nil {
				return
			}
			if err := c.WriteMessage(mt, data); err != nil {
				return
			}
		}
	}))
}

// TestWebSocketTunnelThroughRelay covers the full chain:
//   phone WS client → relay /{hubID}/ws → hub WS (via Dialer) → echo back.
// This is the P1 primitive: the phone's live event stream survives a daemon
// instance switch because the relay re-points the same hubID to the new hub.
func TestWebSocketTunnelThroughRelay(t *testing.T) {
	hub := echoHub(t)
	defer hub.Close()

	relaySrv := New("test-token", nil)
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	defer relayHTTP.Close()

	// Hub dials the relay out (as agenthubd does with -relay).
	relayWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/relay/hub/stable-hub-1?token=test-token"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dialer := &Dialer{
		RelayURL:  relayWS,
		LocalAddr: strings.TrimPrefix(hub.URL, "http://"),
		Handler:   http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }),
	}
	go func() { _ = dialer.Run(ctx) }()

	// Wait for the hub link to register.
	deadline := time.Now().Add(3 * time.Second)
	for {
		relaySrv.mu.RLock()
		linked := relaySrv.hubs["stable-hub-1"] != nil
		relaySrv.mu.RUnlock()
		if linked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hub link never registered")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Phone connects through the relay, with a Bearer token the relay must
	// forward verbatim to the hub's WS handler.
	phoneWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/stable-hub-1/ws"
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer phone-token-123")
	conn, resp, err := websocket.DefaultDialer.Dial(phoneWS, hdr)
	if err != nil {
		if resp != nil {
			t.Fatalf("phone dial = %v (status %d)", err, resp.StatusCode)
		}
		t.Fatalf("phone dial = %v", err)
	}
	defer conn.Close()

	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	if err := conn.WriteMessage(websocket.TextMessage, []byte("hello-tunnel")); err != nil {
		t.Fatalf("write: %v", err)
	}
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read echo: %v", err)
	}
	if string(data) != "hello-tunnel" {
		t.Fatalf("echo = %q, want hello-tunnel", data)
	}
}
