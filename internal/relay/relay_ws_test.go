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

// TestWebSocketTunnelQueryToken covers the V4 phone finding: browsers cannot
// set Authorization headers on WebSocket, so the console authenticates with
// ?token=… in the query. The relay must carry RawQuery into the hub-side
// dial verbatim — dropping it left the daemon dialing /ws with no credential
// and the phone stuck in an ERR_WS_UPGRADE reconnect loop.
func TestWebSocketTunnelQueryToken(t *testing.T) {
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Stand-in for the daemon's auth middleware: query token required.
		if r.URL.Query().Get("token") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte("query-ok:"+r.URL.Query().Get("token")))
	}))
	defer hub.Close()

	relaySrv := New("test-token", nil)
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	defer relayHTTP.Close()

	relayWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/relay/hub/stable-hub-q?token=test-token"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dialer := &Dialer{
		RelayURL:  relayWS,
		LocalAddr: strings.TrimPrefix(hub.URL, "http://"),
		Handler:   http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }),
	}
	go func() { _ = dialer.Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	for {
		relaySrv.mu.RLock()
		linked := relaySrv.hubs["stable-hub-q"] != nil
		relaySrv.mu.RUnlock()
		if linked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hub link never registered")
		}
		time.Sleep(20 * time.Millisecond)
	}

	// Query-token dial, exactly what the phone console sends.
	phoneWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/stable-hub-q/ws?token=phone-query-token&lastSeq=0"
	conn, resp, err := websocket.DefaultDialer.Dial(phoneWS, nil)
	if err != nil {
		if resp != nil {
			t.Fatalf("phone dial = %v (status %d)", err, resp.StatusCode)
		}
		t.Fatalf("phone dial = %v", err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	_, data, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read: %v", err)
	}
	if string(data) != "query-ok:phone-query-token" {
		t.Fatalf("hub saw %q, want query-ok:phone-query-token", data)
	}
}

// TestForwardCarriesQuery covers the HTTP twin of the same bug: list/export
// endpoints read cursor/format/state from query params, and serve() built the
// upstream request from req.Path alone, silently dropping RawQuery.
func TestForwardCarriesQuery(t *testing.T) {
	var gotQuery string
	hub := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotQuery = r.URL.RawQuery
		_, _ = w.Write([]byte("ok"))
	}))
	defer hub.Close()

	relaySrv := New("test-token", nil)
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	defer relayHTTP.Close()

	relayWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/relay/hub/stable-hub-get?token=test-token"
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	dialer := &Dialer{
		RelayURL:  relayWS,
		LocalAddr: strings.TrimPrefix(hub.URL, "http://"),
		Handler:   hub.Config.Handler,
	}
	go func() { _ = dialer.Run(ctx) }()

	deadline := time.Now().Add(3 * time.Second)
	for {
		relaySrv.mu.RLock()
		linked := relaySrv.hubs["stable-hub-get"] != nil
		relaySrv.mu.RUnlock()
		if linked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("hub link never registered")
		}
		time.Sleep(20 * time.Millisecond)
	}

	resp, err := http.Get(relayHTTP.URL + "/stable-hub-get/api/events?limit=7&session=abc")
	if err != nil {
		t.Fatalf("forward GET: %v", err)
	}
	defer resp.Body.Close()
	if gotQuery != "limit=7&session=abc" {
		t.Fatalf("hub saw query %q, want limit=7&session=abc", gotQuery)
	}
}
