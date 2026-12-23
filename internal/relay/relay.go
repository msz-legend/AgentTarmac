// Package relay implements PRD D8's self-hosted public relay: the Hub makes
// an OUTBOUND WebSocket connection to the relay (no public IP / port
// forwarding needed), phone/PC browsers hit the relay, and the relay pipes
// bytes between them without persisting anything (§9 红线 3: 不落地).
//
// Wire format (JSON lines over the hub's WS):
//
//	→ {"id":"n","method":"GET","path":"/api/sessions","header":{...},"body":"base64"}
//	← {"id":"n","status":200,"header":{...},"body":"base64"}
//
// Security (§9): the hub authenticates to the relay with a relay token; the
// browser authenticates to the Hub with the usual Bearer token (the relay
// forwards it untouched and never needs to understand it). TLS terminates at
// the relay (operator supplies certs).
package relay

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

// Server is the self-hosted relay.
type Server struct {
	token string // relay token the hub must present (?token=)
	log   *log.Logger

	mu   sync.RWMutex
	hubs map[string]*hubConn // hubID → live hub connection
	wait map[string]chan *respMsg
	wsWait map[string]chan wsEvent // wsID → WS tunnel events (multi-frame)
	seq  int64
}

type hubConn struct {
	conn *websocket.Conn
	mu   sync.Mutex
	// streams holds a close-signal channel per active browser WS tunnel
	// (wsID → hubDead). When this hub connection dies — disconnect or
	// same-hubID replacement — every channel is closed so the corresponding
	// handleWSForward sends a WS close to the browser instead of leaving the
	// phone with a half-open socket whose tunnel will never carry another
	// frame (V3 finding: client guard saw OPEN and never reconnected).
	// Guarded by Server.mu.
	streams map[string]chan struct{}
	// dead is set when the hub connection has ended and its streams were
	// drained. A handleWSForward racing in after the drain must see this and
	// bail instead of registering a hubDead channel nobody will ever close.
	// Guarded by Server.mu.
	dead bool
}

type reqMsg struct {
	ID     string            `json:"id"`
	Method string            `json:"method"`
	Path   string            `json:"path"`
	Query  string            `json:"query,omitempty"` // RawQuery verbatim (token, cursor, format…)
	Header map[string]string `json:"header,omitempty"`
	Body   string            `json:"body,omitempty"` // base64
}

type respMsg struct {
	ID     string            `json:"id"`
	Status int               `json:"status"`
	Header map[string]string `json:"header,omitempty"`
	Body   string            `json:"body,omitempty"`
	Kind   string            `json:"kind,omitempty"` // ws_open | ws_frame | ws_close (empty = HTTP response)
}

// wsEvent is a decoded WS tunnel frame delivered to a waiting handleWSForward.
type wsEvent struct {
	kind string // ws_open | ws_frame | ws_close
	data []byte
}

// Hub-link keepalive. The daemon dialer arms a 90s read deadline on every
// ReadMessage; without traffic the link died, and the next phone request
// landed in the 8s reconnect window as a 502 (V4 Honor finding: 放行 tap
// failed twice in a row). The relay pings well inside that window.
const (
	hubPingInterval = 25 * time.Second
	hubReadTimeout  = 90 * time.Second
)

// New creates the relay server.
func New(token string, logger *log.Logger) *Server {
	if logger == nil {
		logger = log.Default()
	}
	return &Server{token: token, log: logger, hubs: map[string]*hubConn{}, wait: map[string]chan *respMsg{}, wsWait: map[string]chan wsEvent{}}
}

// Handler mounts the relay routes:
//
//	GET /relay/hub/{hubID}   — hub outbound connection (WS, token-authed)
//	/{hubID}/{rest}          — browser → hub forwarding
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte("relay ok"))
	})
	mux.HandleFunc("/relay/hub/", s.handleHubConnect)
	mux.HandleFunc("/", s.handleForward)
	return mux
}

var up = websocket.Upgrader{
	CheckOrigin:      func(*http.Request) bool { return true },
	Subprotocols:     []string{"agenthub-relay-v1"},
	HandshakeTimeout: 10 * time.Second,
}

// handleHubConnect accepts the hub's outbound connection.
func (s *Server) handleHubConnect(w http.ResponseWriter, r *http.Request) {
	if s.token != "" && r.URL.Query().Get("token") != s.token {
		http.Error(w, "relay: bad token", http.StatusUnauthorized)
		return
	}
	hubID := strings.Trim(strings.TrimPrefix(r.URL.Path, "/relay/hub/"), "/")
	if hubID == "" {
		http.Error(w, "relay: hub id required", http.StatusBadRequest)
		return
	}
	conn, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	// Inbound pongs are control frames: ReadMessage never returns for them,
	// so without this handler the reader deadline expires during exactly the
	// idle periods the ping keepalive is meant to cover.
	conn.SetPongHandler(func(string) error {
		return conn.SetReadDeadline(time.Now().Add(hubReadTimeout))
	})
	s.log.Printf("relay: hub %q connected from %s", hubID, r.RemoteAddr)
	s.mu.Lock()
	if old := s.hubs[hubID]; old != nil {
		_ = old.conn.Close()
	}
	hc := &hubConn{conn: conn, streams: map[string]chan struct{}{}}
	s.hubs[hubID] = hc
	s.mu.Unlock()

	stop := make(chan struct{})
	go func() {
		t := time.NewTicker(hubPingInterval)
		defer t.Stop()
		for {
			select {
			case <-t.C:
				// WriteControl is safe alongside the data writers.
				_ = conn.WriteControl(websocket.PingMessage, []byte{}, time.Now().Add(5*time.Second))
			case <-stop:
				return
			}
		}
	}()

	defer func() {
		close(stop)
		s.mu.Lock()
		if s.hubs[hubID] == hc {
			delete(s.hubs, hubID)
		}
		// Hub is gone: tear down every browser WS tunnel bound to THIS
		// connection. A replacement hub (same hubID) gets fresh tunnels when
		// clients reconnect; leaving the old ones open strands the browser on
		// a socket that can never deliver frames again.
		hc.dead = true
		for id, dead := range hc.streams {
			close(dead)
			delete(hc.streams, id)
		}
		s.mu.Unlock()
		_ = conn.Close()
		s.log.Printf("relay: hub %q disconnected", hubID)
	}()

	// Reader: responses come back on this connection.
	for {
		_ = conn.SetReadDeadline(time.Now().Add(hubReadTimeout))
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return
		}
		var resp respMsg
		if json.Unmarshal(raw, &resp) != nil {
			continue
		}
		if resp.Kind != "" {
			// WS tunnel event: route to its long-lived channel (do NOT delete).
			s.mu.RLock()
			ch := s.wsWait[resp.ID]
			s.mu.RUnlock()
			if ch != nil {
				data, _ := base64.StdEncoding.DecodeString(resp.Body)
				select {
				case ch <- wsEvent{kind: resp.Kind, data: data}:
				default: // tunnel reader gone; drop
				}
			}
			continue
		}
		s.mu.Lock()
		ch := s.wait[resp.ID]
		delete(s.wait, resp.ID)
		s.mu.Unlock()
		if ch != nil {
			ch <- &resp
		}
	}
}

// handleForward pipes a browser request to the hub and streams the answer
// back. Nothing is stored (§9 红线 3).
func (s *Server) handleForward(w http.ResponseWriter, r *http.Request) {
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/"), "/", 2)
	if len(parts) == 0 || parts[0] == "" {
		http.Error(w, "relay: use /{hubID}/…", http.StatusNotFound)
		return
	}
	// "/{hubID}" without a trailing slash has no rest part; browsers hit this
	// when a user trims the URL. Redirect to the canonical entry instead of
	// panicking on parts[1].
	if len(parts) == 1 {
		http.Redirect(w, r, "/"+parts[0]+"/", http.StatusMovedPermanently)
		return
	}
	hubID, path := parts[0], "/"+parts[1]
	// r.URL.Path excludes the query string; the daemon reads WS tokens and
	// list cursors from query params (bearerToken / parseEventCursor), so the
	// tunnel must carry RawQuery verbatim or every query-authenticated
	// request degrades (V4 phone finding: /ws token dropped → bad handshake).
	query := r.URL.RawQuery

	s.mu.RLock()
	hub := s.hubs[hubID]
	s.mu.RUnlock()
	if hub == nil {
		http.Error(w, "relay: hub "+hubID+" offline", http.StatusBadGateway)
		return
	}
	// WebSocket upgrade: tunnel /{hubID}/ws to the hub's own WS endpoint.
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		s.handleWSForward(w, r, hub, path, query)
		return
	}

	body, err := io.ReadAll(io.LimitReader(r.Body, 16<<20))
	if err != nil {
		http.Error(w, "relay: read body", http.StatusBadRequest)
		return
	}
	header := map[string]string{}
	for k, vs := range r.Header {
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Content-Type") {
			header[k] = strings.Join(vs, ",")
		}
	}
	s.mu.Lock()
	s.seq++
	seq := s.seq
	ch := make(chan *respMsg, 1)
	s.wait[formatID(seq)] = ch
	s.mu.Unlock()

	req := reqMsg{ID: formatID(seq), Method: r.Method, Path: path, Query: query, Header: header, Body: base64.StdEncoding.EncodeToString(body)}
	raw, _ := json.Marshal(req)
	hub.mu.Lock()
	err = hub.conn.WriteMessage(websocket.TextMessage, raw)
	hub.mu.Unlock()
	if err != nil {
		s.mu.Lock()
		delete(s.wait, req.ID)
		s.mu.Unlock()
		http.Error(w, "relay: hub write failed", http.StatusBadGateway)
		return
	}

	select {
	case resp := <-ch:
		for k, v := range resp.Header {
			w.Header().Set(k, v)
		}
		if resp.Header["Content-Type"] == "" {
			w.Header().Set("Content-Type", "application/json")
		}
		raw, _ := base64.StdEncoding.DecodeString(resp.Body)
		w.WriteHeader(resp.Status)
		_, _ = w.Write(raw)
	case <-time.After(30 * time.Second):
		s.mu.Lock()
		delete(s.wait, req.ID)
		s.mu.Unlock()
		http.Error(w, "relay: hub timeout", http.StatusGatewayTimeout)
	case <-r.Context().Done():
		// Client gave up (navigation cancelled): drop the pending entry so a
		// late hub response cannot leak the channel (codex review finding).
		s.mu.Lock()
		delete(s.wait, req.ID)
		s.mu.Unlock()
	}
}

// handleWSForward bridges a browser/phone WS connection to the hub over the
// existing JSON-over-WS hub link. The relay never reads payload semantics —
// it just relays base64 frames both ways (§9 红线 3: 不落地).
func (s *Server) handleWSForward(w http.ResponseWriter, r *http.Request, hub *hubConn, path, query string) {
	upgrader := websocket.Upgrader{
		CheckOrigin:      func(*http.Request) bool { return true },
		HandshakeTimeout: 10 * time.Second,
	}
	browser, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer browser.Close()

	s.mu.Lock()
	if hub.dead {
		// Hub died between routing and setup; nothing will ever answer this
		// tunnel. Close immediately so the client reconnects against the
		// (possibly replaced) hub.
		s.mu.Unlock()
		_ = browser.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, "hub offline"))
		return
	}
	s.seq++
	wsID := "ws-" + strconv.FormatInt(s.seq, 10)
	ch := make(chan wsEvent, 16)
	s.wsWait[wsID] = ch
	// Bind this tunnel to the hub connection it was opened against. If that
	// hub dies (or is replaced by a same-hubID dial-in), hubDead is closed and
	// the writer goroutine below tears the browser socket down — without it
	// the phone keeps a half-open WS whose guard (readyState OPEN) blocks
	// reconnect forever (V3 cross-instance switch finding).
	hubDead := make(chan struct{})
	if hub.streams != nil {
		hub.streams[wsID] = hubDead
	}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.wsWait, wsID)
		if hub.streams != nil {
			delete(hub.streams, wsID)
		}
		s.mu.Unlock()
		closeReq, _ := json.Marshal(reqMsg{ID: wsID, Method: "WS_CLOSE"})
		hub.mu.Lock()
		_ = hub.conn.WriteMessage(websocket.TextMessage, closeReq)
		hub.mu.Unlock()
	}()

	// Forward auth headers verbatim — the Hub's /ws is Bearer-protected.
	header := map[string]string{}
	for k, vs := range r.Header {
		if strings.EqualFold(k, "Authorization") || strings.EqualFold(k, "Cookie") {
			header[k] = strings.Join(vs, ",")
		}
	}
	openReq, _ := json.Marshal(reqMsg{ID: wsID, Method: "WS_OPEN", Path: path, Query: query, Header: header})
	hub.mu.Lock()
	err = hub.conn.WriteMessage(websocket.TextMessage, openReq)
	hub.mu.Unlock()
	if err != nil {
		return
	}

	done := make(chan struct{})
	go func() {
		for {
			select {
			case ev := <-ch:
				switch ev.kind {
				case "ws_frame":
					if err := browser.WriteMessage(websocket.TextMessage, ev.data); err != nil {
						return
					}
				case "ws_close":
					_ = browser.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""))
					return
				}
			case <-hubDead:
				// Hub connection gone: close the browser side so the client's
				// onclose fires and it can reconnect (onto the replacement hub).
				_ = browser.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseGoingAway, "hub disconnected"))
				return
			case <-done:
				return
			}
		}
	}()

	for {
		mt, data, err := browser.ReadMessage()
		if err != nil {
			break
		}
		if mt != websocket.TextMessage && mt != websocket.BinaryMessage {
			continue
		}
		frameReq, _ := json.Marshal(reqMsg{ID: wsID, Method: "WS_FRAME", Body: base64.StdEncoding.EncodeToString(data)})
		hub.mu.Lock()
		err = hub.conn.WriteMessage(websocket.TextMessage, frameReq)
		hub.mu.Unlock()
		if err != nil {
			break
		}
	}
	close(done)
}

func formatID(seq int64) string {
	return "req-" + strconv.FormatInt(seq, 10)
}

// Dialer is the hub-side outbound connection to the relay. Requests arriving
// on the relay are served by handler and answered back over the same WS.
type Dialer struct {
	RelayURL string // wss://host/relay/hub/{id}?token=…
	Handler  http.Handler
	LocalAddr string // host:port of the local daemon WS (e.g. 127.0.0.1:8799), for WS tunnels
	Log      *log.Logger

	mu sync.Mutex // serializes response writes on one WS connection
	wsSessions map[string]*wsSession // wsID → local WS connection
	wsPending  map[string][][]byte   // wsID → frames arriving before WS_OPEN completes
}

type wsSession struct {
	conn *websocket.Conn
	mu   sync.Mutex
}

// Run dials the relay and serves forwarded requests until ctx is cancelled,
// reconnecting with capped backoff (500ms → 8s, same as the console WS).
func (d *Dialer) Run(ctx context.Context) error {
	backoff := 500 * time.Millisecond
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		err := d.once(ctx)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if d.Log != nil {
			d.Log.Printf("relay link down (%v), retrying in %s", err, backoff)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(backoff):
		}
		if backoff < 8*time.Second {
			backoff *= 2
		}
	}
}

func (d *Dialer) once(ctx context.Context) error {
	conn, _, err := websocket.DefaultDialer.DialContext(ctx, d.RelayURL, nil)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Relay keepalive: reset the deadline and answer. Set once before the
	// read loop — idle periods are exactly when pings must extend the
	// deadline, and gorilla processes control frames inside ReadMessage, so
	// this handler is the only chance to do it between data messages.
	conn.SetPingHandler(func(appData string) error {
		pongErr := conn.WriteControl(websocket.PongMessage, []byte(appData), time.Now().Add(5*time.Second))
		_ = conn.SetReadDeadline(time.Now().Add(hubReadTimeout))
		return pongErr
	})
	if d.Log != nil {
		d.Log.Printf("relay link up: %s", d.RelayURL)
	}
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		conn.SetReadDeadline(time.Now().Add(hubReadTimeout))
		_, raw, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var req reqMsg
		if json.Unmarshal(raw, &req) != nil {
			continue
		}
		if req.Method == "WS_OPEN" || req.Method == "WS_FRAME" || req.Method == "WS_CLOSE" {
			go d.serveWS(conn, req)
			continue
		}
		go d.serve(conn, req)
	}
}

// serveWS handles one WS tunnel control message from the relay.
func (d *Dialer) serveWS(conn *websocket.Conn, req reqMsg) {
	switch req.Method {
	case "WS_OPEN":
		if d.LocalAddr == "" {
			d.sendWSEvent(conn, req.ID, "ws_close", nil)
			return
		}
		wsURL := "ws://" + d.LocalAddr + req.Path
		if req.Query != "" {
			wsURL += "?" + req.Query
		}
		hdr := http.Header{}
		for k, v := range req.Header {
			hdr.Set(k, v)
		}
		local, _, err := websocket.DefaultDialer.Dial(wsURL, hdr)
		if err != nil {
			if d.Log != nil {
				d.Log.Printf("relay ws tunnel: dial local %s: %v", wsURL, err)
			}
			d.sendWSEvent(conn, req.ID, "ws_close", nil)
			return
		}
		sess := &wsSession{conn: local}
		d.mu.Lock()
		if d.wsSessions == nil {
			d.wsSessions = map[string]*wsSession{}
		}
		if d.wsPending == nil {
			d.wsPending = map[string][][]byte{}
		}
		d.wsSessions[req.ID] = sess
		pending := d.wsPending[req.ID]
		delete(d.wsPending, req.ID)
		d.mu.Unlock()
		// Flush frames that arrived before the local WS was ready (race on
		// reconnect: phone may send immediately after the relay accepts).
		for _, early := range pending {
			sess.mu.Lock()
			_ = sess.conn.WriteMessage(websocket.TextMessage, early)
			sess.mu.Unlock()
		}
		d.sendWSEvent(conn, req.ID, "ws_open", nil)
		// local hub → relay (frames)
		for {
			_, data, err := local.ReadMessage()
			if err != nil {
				break
			}
			d.sendWSEvent(conn, req.ID, "ws_frame", data)
		}
		d.sendWSEvent(conn, req.ID, "ws_close", nil)
		d.mu.Lock()
		delete(d.wsSessions, req.ID)
		d.mu.Unlock()
		_ = local.Close()
	case "WS_FRAME":
		data, _ := base64.StdEncoding.DecodeString(req.Body)
		d.mu.Lock()
		sess := d.wsSessions[req.ID]
		if sess == nil {
			// Buffer early frames until WS_OPEN finishes dialing the local hub.
			if d.wsPending == nil {
				d.wsPending = map[string][][]byte{}
			}
			d.wsPending[req.ID] = append(d.wsPending[req.ID], data)
			d.mu.Unlock()
		} else {
			// Release d.mu before taking sess.mu to keep lock order consistent
			// with WS_OPEN's flush (which takes sess.mu after releasing d.mu).
			sess.mu.Lock()
			d.mu.Unlock()
			_ = sess.conn.WriteMessage(websocket.TextMessage, data)
			sess.mu.Unlock()
		}
	case "WS_CLOSE":
		d.mu.Lock()
		sess := d.wsSessions[req.ID]
		delete(d.wsSessions, req.ID)
		delete(d.wsPending, req.ID)
		d.mu.Unlock()
		if sess != nil {
			_ = sess.conn.Close()
		}
	}
}

// sendWSEvent writes one WS tunnel response frame on the shared hub WS.
func (d *Dialer) sendWSEvent(conn *websocket.Conn, id, kind string, data []byte) {
	resp := respMsg{ID: id, Kind: kind, Body: base64.StdEncoding.EncodeToString(data)}
	out, _ := json.Marshal(resp)
	d.mu.Lock()
	_ = conn.WriteMessage(websocket.TextMessage, out)
	d.mu.Unlock()
}

// serve executes one forwarded request against the local handler and writes
// the response back.
func (d *Dialer) serve(conn *websocket.Conn, req reqMsg) {
	defer func() { _ = recover() }()
	body, _ := base64.StdEncoding.DecodeString(req.Body)
	target := "http://local" + req.Path
	if req.Query != "" {
		target += "?" + req.Query
	}
	r, err := http.NewRequest(req.Method, target, bytes.NewReader(body))
	if err != nil {
		return
	}
	for k, v := range req.Header {
		r.Header.Set(k, v)
	}
	rec := newCaptureRecorder(r)
	d.Handler.ServeHTTP(rec, r)

	raw := rec.body
	resp := respMsg{
		ID:     req.ID,
		Status: rec.status,
		Header: map[string]string{"Content-Type": rec.header.Get("Content-Type")},
		Body:   base64.StdEncoding.EncodeToString(raw),
	}
	out, _ := json.Marshal(resp)
	d.mu.Lock()
	_ = conn.WriteMessage(websocket.TextMessage, out)
	d.mu.Unlock()
}

// captureRecorder implements http.ResponseWriter for relayed requests.
type captureRecorder struct {
	header http.Header
	status int
	body   []byte
	req    *http.Request
}

func newCaptureRecorder(r *http.Request) *captureRecorder {
	return &captureRecorder{header: http.Header{}, status: 200, req: r}
}

func (c *captureRecorder) Header() http.Header  { return c.header }
func (c *captureRecorder) WriteHeader(code int) { c.status = code }
func (c *captureRecorder) Write(p []byte) (int, error) {
	c.body = append(c.body, p...)
	return len(p), nil
}
