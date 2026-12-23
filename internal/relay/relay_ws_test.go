package relay

import (
	"context"
	"net"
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

// dialHubAndWait links a Dialer to the relay and blocks until the hub is
// registered. Shared by the hub-teardown regression tests below.
func dialHubAndWait(t *testing.T, relaySrv *Server, relayHTTP *httptest.Server, hubID, localAddr string) (*Dialer, context.CancelFunc) {
	t.Helper()
	relayWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/relay/hub/" + hubID + "?token=test-token"
	ctx, cancel := context.WithCancel(context.Background())
	dialer := &Dialer{
		RelayURL:  relayWS,
		LocalAddr: localAddr,
		Handler:   http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.NotFound(w, r) }),
	}
	go func() { _ = dialer.Run(ctx) }()
	deadline := time.Now().Add(3 * time.Second)
	for {
		relaySrv.mu.RLock()
		linked := relaySrv.hubs[hubID] != nil
		relaySrv.mu.RUnlock()
		if linked {
			return dialer, cancel
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatal("hub link never registered")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestBrowserWSClosedWhenHubDies covers the V3 cross-instance finding: when
// the hub connection ends, every browser WS tunnel bound to it must be
// closed. Before the fix the relay left the phone on a half-open socket —
// frames could never arrive again, but the client's readyState-OPEN guard
// blocked reconnect, so the console froze until a cold start.
func TestBrowserWSClosedWhenHubDies(t *testing.T) {
	hub := echoHub(t)
	defer hub.Close()

	relaySrv := New("test-token", nil)
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	defer relayHTTP.Close()

	_, cancel := dialHubAndWait(t, relaySrv, relayHTTP, "stable-hub-die", strings.TrimPrefix(hub.URL, "http://"))

	phoneWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/stable-hub-die/ws?token=phone-token"
	conn, _, err := websocket.DefaultDialer.Dial(phoneWS, nil)
	if err != nil {
		t.Fatalf("phone dial = %v", err)
	}
	defer conn.Close()

	// Kill the hub link; the tunnel must tear down promptly.
	cancel()
	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("phone read succeeded after hub death, want close")
	} else if !websocket.IsCloseError(err, websocket.CloseGoingAway, websocket.CloseNormalClosure, websocket.CloseAbnormalClosure) && !strings.Contains(err.Error(), "close") {
		// Any close-shaped error is acceptable; a timeout is not.
		if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
			t.Fatalf("phone socket stayed open after hub death: %v", err)
		}
	}
}

// TestBrowserWSClosedOnHubReplacement covers the exact V3 switch: a second
// daemon dials in with the SAME hubID, the relay replaces the hub
// connection, and the phone's existing tunnel (bound to the old connection)
// must close so the client reconnects onto the new hub.
func TestBrowserWSClosedOnHubReplacement(t *testing.T) {
	hub := echoHub(t)
	defer hub.Close()

	relaySrv := New("test-token", nil)
	relayHTTP := httptest.NewServer(relaySrv.Handler())
	defer relayHTTP.Close()

	_, cancel1 := dialHubAndWait(t, relaySrv, relayHTTP, "stable-hub-swap", strings.TrimPrefix(hub.URL, "http://"))
	defer cancel1()

	phoneWS := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/stable-hub-swap/ws?token=phone-token"
	conn, _, err := websocket.DefaultDialer.Dial(phoneWS, nil)
	if err != nil {
		t.Fatalf("phone dial = %v", err)
	}
	defer conn.Close()

	// Second hub dials in raw (no Dialer reconnect loop) with the same hubID.
	relayWS2 := "ws" + strings.TrimPrefix(relayHTTP.URL, "http") + "/relay/hub/stable-hub-swap?token=test-token"
	hub2, _, err := websocket.DefaultDialer.Dial(relayWS2, nil)
	if err != nil {
		t.Fatalf("hub2 dial = %v", err)
	}
	defer hub2.Close()
	go func() { for { if _, _, err := hub2.ReadMessage(); err != nil { return } } }()

	_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	if _, _, err := conn.ReadMessage(); err == nil {
		t.Fatal("phone read succeeded after hub replacement, want close")
	} else if netErr, ok := err.(net.Error); ok && netErr.Timeout() {
		t.Fatalf("phone socket stayed open after hub replacement: %v", err)
	}
}
