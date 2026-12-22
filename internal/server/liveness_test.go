package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
)

// TestAgentConfigConnectedLiveness pins the O1 semantics (PRD v0.5): the
// .connected flag on GET /api/agent-configs must reflect LIVE connectors
// (role=connector&kind sockets) and fresh hook intake — never the static
// adapter registry that always contains the built-in kinds.
func TestAgentConfigConnectedLiveness(t *testing.T) {
	ts, bridge, store := newTestDaemon(t)
	ctx := context.Background()
	cfg := &acpclient.AgentConfig{Kind: "ghost_agent", DisplayName: "Ghost",
		AttachMode: "acp-connector", Enabled: true, Status: "verified",
		CreatedAt: time.Now().Unix(), UpdatedAt: time.Now().Unix()}
	if err := store.UpsertAgentConfig(ctx, cfg); err != nil {
		t.Fatalf("UpsertAgentConfig: %v", err)
	}

	getConnected := func(kind string) *bool {
		t.Helper()
		req, _ := http.NewRequest("GET", ts.URL+"/api/agent-configs", nil)
		req.Header.Set("Authorization", "Bearer "+testToken)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatalf("GET agent-configs: %v", err)
		}
		defer resp.Body.Close()
		var j struct {
			Configs []struct {
				Kind      string `json:"kind"`
				Connected bool   `json:"connected"`
			} `json:"configs"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&j); err != nil {
			t.Fatalf("decode: %v", err)
		}
		for _, c := range j.Configs {
			if c.Kind == kind {
				v := c.Connected
				return &v
			}
		}
		t.Fatalf("kind %q missing from configs", kind)
		return nil
	}

	if got := getConnected("ghost_agent"); *got {
		t.Fatalf("ghost_agent connected before any connector dialed")
	}

	wsURL, _ := url.Parse(ts.URL)
	wsURL.Scheme = "ws"
	wsURL.Path = "/ws"
	q := url.Values{}
	q.Set("token", testToken)
	q.Set("role", "connector")
	q.Set("kind", "ghost_agent")
	wsURL.RawQuery = q.Encode()
	conn, wsResp, err := websocket.DefaultDialer.Dial(wsURL.String(), nil)
	if err != nil {
		status, body := "<no resp>", ""
		if wsResp != nil {
			status = wsResp.Status
			b := make([]byte, 256)
			n, _ := wsResp.Body.Read(b)
			wsResp.Body.Close()
			body = string(b[:n])
		}
		t.Fatalf("dial connector ws: %v (status=%s body=%q url=%s)", err, status, body, wsURL.String())
	}
	// Consume the hello control frame so the handler is fully past upgrade.
	_ = conn.SetReadDeadline(time.Now().Add(3 * time.Second))
	var hello map[string]any
	if err := conn.ReadJSON(&hello); err != nil {
		t.Fatalf("read hello: %v", err)
	}
	if hello["type"] != "hello" {
		t.Fatalf("first frame = %v, want hello", hello["type"])
	}
	if got := getConnected("ghost_agent"); !*got {
		t.Fatalf("ghost_agent not connected while its connector socket is live")
	}

	conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for {
		if got := getConnected("ghost_agent"); !*got {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("ghost_agent still connected after connector socket closed")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// Hook intake freshness: TouchHookKind marks connected within the TTL and
	// decays to not-connected past it (display-only heuristic).
	bridge.TouchHookKind("hooky")
	if !bridge.KindConnected("hooky") {
		t.Fatalf("hooky should be connected right after a hook touch")
	}
	bridge.connMu.Lock()
	bridge.hookSeen["hooky"] = time.Now().Add(-hookSeenTTL - time.Second)
	bridge.connMu.Unlock()
	if bridge.KindConnected("hooky") {
		t.Fatalf("hooky should decay past hookSeenTTL")
	}
}
