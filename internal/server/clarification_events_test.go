package server

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
)

// wsEvents collects raw WS broadcast frames from a test daemon.
func wsEvents(t *testing.T, tsURL string) chan map[string]any {
	t.Helper()
	wsURL := "ws" + strings.TrimPrefix(tsURL, "http") + "/ws?token=" + testToken
	conn, _, err := websocket.DefaultDialer.Dial(wsURL, nil)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	out := make(chan map[string]any, 128)
	go func() {
		for {
			_, raw, err := conn.ReadMessage()
			if err != nil {
				return
			}
			var m map[string]any
			if json.Unmarshal(raw, &m) == nil {
				out <- m
			}
		}
	}()
	return out
}

func collectEvent(t *testing.T, events chan map[string]any, wantType string) map[string]any {
	t.Helper()
	deadline := time.After(5 * time.Second)
	for {
		select {
		case m := <-events:
			if m["type"] == wantType {
				return m
			}
		case <-deadline:
			t.Fatalf("timeout waiting for WS event %q", wantType)
		}
	}
}

func countEvent(events chan map[string]any, wantType string) int {
	n := 0
	for {
		select {
		case m := <-events:
			if m["type"] == wantType {
				n++
			}
		default:
			return n
		}
	}
}

// TestEmitFrameClarificationAndSessionEnd covers PRD §3.3/§3.4 event
// deduplication on session/update frames plus the answer route contract.
func TestEmitFrameClarificationAndSessionEnd(t *testing.T) {
	db, err := acpclient.InitDB(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	store := acpclient.NewStore(db)
	bridge := NewBridge(nil)
	srv := NewServer("127.0.0.1:0", bridge, store, testToken, nil)
	adapter, err := acpclient.NewClaudeCodeAdapter(store, srv)
	if err != nil {
		t.Fatalf("NewClaudeCodeAdapter: %v", err)
	}
	if err := bridge.Register(adapter); err != nil {
		t.Fatalf("Register: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	ctx := t.Context()
	if err := store.CreateSession(ctx, &acpclient.Session{
		ID: "clr-sess-1", AgentKind: acpclient.AgentKindClaudeCode,
		CWD: "D:\\work\\demo", Title: "修复登录页", Status: acpclient.StatusRunning,
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.InsertTask(ctx, &acpclient.Task{
		ID: "task-clr-1", AgentKind: acpclient.AgentKindClaudeCode,
		SessionID: "clr-sess-1", Prompt: "请选择配色方案", State: acpclient.TaskRunning,
	}); err != nil {
		t.Fatalf("AddTask: %v", err)
	}
	events := wsEvents(t, ts.URL)
	// Drain the hello control frame emitted on WS connect.
	collectEvent(t, events, "hello")

	awaiting := mustJSON(map[string]any{"sessionId": "clr-sess-1", "status": acpclient.StatusAwaitingInput})
	srv.EmitFrame("session/update", awaiting)
	frameOut := collectEvent(t, events, "frame.out")
	if frameOut["method"] != "session/update" {
		t.Fatalf("frame.out = %v", frameOut)
	}
	first := collectEvent(t, events, "clarification_request")
	requestID, _ := first["requestId"].(string)
	if !strings.HasPrefix(requestID, "clr_") {
		t.Fatalf("requestId = %q, want clr_ prefix", requestID)
	}
	if first["sessionId"] != "clr-sess-1" || first["agentKind"] != acpclient.AgentKindClaudeCode {
		t.Fatalf("clarification_request attribution: %v", first)
	}
	if first["question"] != "请选择配色方案" || first["cwd"] != "D:\\work\\demo" {
		t.Fatalf("clarification_request context: %v", first)
	}
	if first["ts"] == nil {
		t.Fatalf("clarification_request missing ts: %v", first)
	}
	// The status event is also recorded in the UI event ring.
	_, evs := getJSON(t, ts.URL+"/api/events", testToken)
	var sawStatus bool
	for _, raw := range evs["events"].([]any) {
		e := raw.(map[string]any)
		if e["type"] == "status" {
			sawStatus = true
		}
	}
	if !sawStatus {
		t.Fatal("status UIEvent missing from /api/events")
	}

	// Repeated awaiting_input frames must not re-broadcast.
	srv.EmitFrame("session/update", awaiting)
	srv.EmitFrame("session/update", awaiting)
	if n := countEvent(events, "clarification_request"); n != 0 {
		t.Fatalf("duplicate clarification_request broadcasts: %d", n)
	}

	// Empty answer → 400; unauthenticated → 401.
	resp, _ := postJSON(t, ts.URL+"/api/clarifications/"+requestID+"/answer", "",
		map[string]any{"answer": "深色"})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated answer status = %d, want 401", resp.StatusCode)
	}
	resp, _ = postJSON(t, ts.URL+"/api/clarifications/"+requestID+"/answer", testToken,
		map[string]any{"answer": "   "})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("blank answer status = %d, want 400", resp.StatusCode)
	}

	// No online waiter → delivered=false, but agent.response still broadcast.
	resp, out := postJSON(t, ts.URL+"/api/clarifications/"+requestID+"/answer", testToken,
		map[string]any{"answer": "深色"})
	if resp.StatusCode != http.StatusOK || out["ok"] != true || out["delivered"] != false {
		t.Fatalf("answer response = %d %v", resp.StatusCode, out)
	}
	agentResp := collectEvent(t, events, "agent.response")
	if agentResp["requestId"] != requestID || agentResp["error"] != "" {
		t.Fatalf("agent.response = %v", agentResp)
	}
	var result map[string]string
	if err := json.Unmarshal(mustJSON(agentResp["result"]), &result); err != nil || result["answer"] != "深色" {
		t.Fatalf("agent.response result = %v (%v)", agentResp["result"], err)
	}

	// Online waiter → delivered=true.
	bridge.RegisterClarificationWaiter(requestID)
	resp, out = postJSON(t, ts.URL+"/api/clarifications/"+requestID+"/answer", testToken,
		map[string]any{"answer": "浅色"})
	if resp.StatusCode != http.StatusOK || out["delivered"] != true {
		t.Fatalf("online answer response = %d %v", resp.StatusCode, out)
	}
	collectEvent(t, events, "agent.response")

	// Terminal state: session_end deduped by sessionId+status, and failure push preserved.
	completed := mustJSON(map[string]any{"sessionId": "clr-sess-1", "status": acpclient.StatusCompleted, "content": "完成"})
	srv.EmitFrame("session/update", completed)
	end := collectEvent(t, events, "session_end")
	if end["sessionId"] != "clr-sess-1" || end["status"] != acpclient.StatusCompleted ||
		end["agentKind"] != acpclient.AgentKindClaudeCode || end["summary"] != "完成" {
		t.Fatalf("session_end = %v", end)
	}
	srv.EmitFrame("session/update", completed)
	if n := countEvent(events, "session_end"); n != 0 {
		t.Fatalf("duplicate session_end broadcasts: %d", n)
	}

	// Different terminal status emits once; awaiting_input can fire again after end.
	srv.EmitFrame("session/update", mustJSON(map[string]any{"sessionId": "clr-sess-1", "status": acpclient.StatusFailed, "error": "boom"}))
	failed := collectEvent(t, events, "session_end")
	if failed["status"] != acpclient.StatusFailed || failed["summary"] != "boom" {
		t.Fatalf("failed session_end = %v", failed)
	}
	srv.EmitFrame("session/update", awaiting)
	collectEvent(t, events, "clarification_request")
}

// TestSessionEndSummaryTruncated verifies PRD v0.5 O7: session_end summaries
// are capped at 120 runes server-side on both the ACP frame and hook paths,
// so no consumer ever receives agent output verbatim.
func TestSessionEndSummaryTruncated(t *testing.T) {
	db, err := acpclient.InitDB(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	store := acpclient.NewStore(db)
	bridge := NewBridge(nil)
	srv := NewServer("127.0.0.1:0", bridge, store, testToken, nil)
	adapter, err := acpclient.NewClaudeCodeAdapter(store, srv)
	if err != nil {
		t.Fatalf("NewClaudeCodeAdapter: %v", err)
	}
	if err := bridge.Register(adapter); err != nil {
		t.Fatalf("Register: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	events := wsEvents(t, ts.URL)
	collectEvent(t, events, "hello")

	long := strings.Repeat("输", 300)
	srv.EmitFrame("session/update", mustJSON(map[string]any{
		"sessionId": "trunc-sess-1", "status": acpclient.StatusCompleted, "content": long,
	}))
	end := collectEvent(t, events, "session_end")
	got, _ := end["summary"].(string)
	if n := len([]rune(got)); n != 121 || !strings.HasSuffix(got, "…") {
		t.Fatalf("summary runes = %d, suffix ok = %v (want 121 + …)", n, strings.HasSuffix(got, "…"))
	}

	resp, out := postJSON(t, ts.URL+"/api/hook/intake", testToken, map[string]any{
		// Different sessionId: session_end is deduped per (sessionId,status),
		// and trunc-sess-1/completed was just claimed by the frame path above.
		"eventType":  "session_end",
		"session_id": "trunc-sess-2",
		"status":     "completed",
		"summary":    long,
		"agent_kind": "claude_code",
	})
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("hook session_end = %d %v", resp.StatusCode, out)
	}
	end = collectEvent(t, events, "session_end")
	got, _ = end["summary"].(string)
	if n := len([]rune(got)); n != 121 || !strings.HasSuffix(got, "…") {
		t.Fatalf("hook summary runes = %d, suffix ok = %v (want 121 + …)", n, strings.HasSuffix(got, "…"))
	}
}

// TestClarificationResolvedEvent verifies PRD v0.5 O4: answering a
// clarification records a clarification_resolved UIEvent (ring + WS) so page
// reloads can rebuild the queue without resurrecting answered cards.
func TestClarificationResolvedEvent(t *testing.T) {
	db, err := acpclient.InitDB(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	store := acpclient.NewStore(db)
	bridge := NewBridge(nil)
	srv := NewServer("127.0.0.1:0", bridge, store, testToken, nil)
	adapter, err := acpclient.NewClaudeCodeAdapter(store, srv)
	if err != nil {
		t.Fatalf("NewClaudeCodeAdapter: %v", err)
	}
	if err := bridge.Register(adapter); err != nil {
		t.Fatalf("Register: %v", err)
	}
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	events := wsEvents(t, ts.URL)
	collectEvent(t, events, "hello")

	srv.EmitFrame("session/update", mustJSON(map[string]any{
		"sessionId": "clr-sess-res-1", "status": acpclient.StatusAwaitingInput,
	}))
	clar := collectEvent(t, events, "clarification_request")
	reqID, _ := clar["requestId"].(string)
	if !strings.HasPrefix(reqID, "clr_") {
		t.Fatalf("requestId = %q, want clr_ prefix", reqID)
	}

	resp, out := postJSON(t, ts.URL+"/api/clarifications/"+reqID+"/answer", testToken,
		map[string]any{"answer": "使用方案 A"})
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("answer = %d %v", resp.StatusCode, out)
	}

	resolved := collectEvent(t, events, "clarification_resolved")
	sid, _ := resolved["sessionId"].(string)
	if sid == "" {
		sid, _ = resolved["session_id"].(string)
	}
	if sid != "clr-sess-res-1" {
		t.Fatalf("clarification_resolved session = %v", resolved)
	}
	rid, _ := resolved["requestId"].(string)
	if rid != reqID {
		t.Fatalf("clarification_resolved requestId = %q, want %q", rid, reqID)
	}
	// No waiter is registered in this flow: the ledger/WS marker must not
	// claim delivery just because the local broadcast succeeded (real-device
	// acceptance found the HTTP response said false while the event said true).
	if delivered, ok := resolved["delivered"].(bool); !ok || delivered {
		t.Fatalf("clarification_resolved delivered = %v, want false without a waiter", resolved["delivered"])
	}
}

// TestHookStatusEventIntake verifies eventType=clarification / session_end
// never goes through IntakeToolCall and reuses canonicalHookSessionID.
func TestHookStatusEventIntake(t *testing.T) {
	ts, _, _ := newTestDaemon(t)
	events := wsEvents(t, ts.URL)

	resp, out := postJSON(t, ts.URL+"/api/hook/intake", testToken, map[string]any{
		"eventType":  "clarification",
		"session_id": "hook-clar-1",
		"cwd":        "D:\\hook\\proj",
		"message":    "Which environment?",
		"agent_kind": "claude_code",
	})
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("clarification hook intake = %d %v", resp.StatusCode, out)
	}
	clar := collectEvent(t, events, "clarification_request")
	if clar["sessionId"] != "hook-clar-1" || clar["question"] != "Which environment?" ||
		clar["cwd"] != "D:\\hook\\proj" {
		t.Fatalf("hook clarification_request = %v", clar)
	}
	requestID, _ := clar["requestId"].(string)
	if !strings.HasPrefix(requestID, "clr_") {
		t.Fatalf("hook requestId = %q", requestID)
	}
	if n := countEvent(events, "permission_request") + countEvent(events, "frame.out"); n != 0 {
		t.Fatalf("status hook should not enter IntakeToolCall, got %d gate events", n)
	}

	resp, out = postJSON(t, ts.URL+"/api/hook/intake", testToken, map[string]any{
		"eventType":  "session_end",
		"session_id": "hook-clar-1",
		"status":     "failed",
		"summary":    "Task failed",
		"agent_kind": "claude_code",
	})
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("session_end hook intake = %d %v", resp.StatusCode, out)
	}
	end := collectEvent(t, events, "session_end")
	if end["sessionId"] != "hook-clar-1" || end["status"] != "failed" || end["summary"] != "Task failed" {
		t.Fatalf("hook session_end = %v", end)
	}
}

// TestClarificationRehydratesAfterRestart covers the real-device acceptance
// finding: after a daemon restart the console rebuilt the pending card from
// the durable event log, but POST answer returned 404 "unknown clarification"
// because the server-side registry was memory-only. NewServer must rebuild
// it from history (and still report delivered=false without a waiter).
func TestClarificationRehydratesAfterRestart(t *testing.T) {
	db, err := acpclient.InitDB(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	store := acpclient.NewStore(db)

	// First daemon lifetime: session enters awaiting_input.
	bridge := NewBridge(nil)
	srv := NewServer("127.0.0.1:0", bridge, store, testToken, nil)
	adapter, err := acpclient.NewClaudeCodeAdapter(store, srv)
	if err != nil {
		t.Fatalf("NewClaudeCodeAdapter: %v", err)
	}
	if err := bridge.Register(adapter); err != nil {
		t.Fatalf("Register: %v", err)
	}
	// EmitFrame alone only broadcasts; a real run has a persisted session row.
	// Create the awaiting_input session the adapter would have written.
	if err := store.CreateSession(context.Background(), &acpclient.Session{
		ID: "clr-restart-1", Status: acpclient.StatusAwaitingInput,
	}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	srv.EmitFrame("session/update", mustJSON(map[string]any{
		"sessionId": "clr-restart-1", "status": acpclient.StatusAwaitingInput,
	}))
	evs := bridge.UIEvents()
	var reqID string
	for _, e := range evs {
		if e.Type == "clarification_request" {
			if id, _ := e.Payload["requestId"].(string); id != "" {
				reqID = id
			}
		}
	}
	if reqID == "" {
		t.Fatalf("no clarification_request recorded; events=%v", evs)
	}

	// Second daemon lifetime on the same store: fresh bridge, same history.
	bridge2 := NewBridge(nil)
	srv2 := NewServer("127.0.0.1:0", bridge2, store, testToken, nil)
	ts := httptest.NewServer(srv2.Handler())
	t.Cleanup(ts.Close)

	resp, out := postJSON(t, ts.URL+"/api/clarifications/"+reqID+"/answer", testToken,
		map[string]any{"answer": "备份后继续"})
	if resp.StatusCode != http.StatusOK || out["ok"] != true {
		t.Fatalf("answer after restart = %d %v, want 200 ok (registry must rehydrate)", resp.StatusCode, out)
	}
	if out["delivered"] != false {
		t.Fatalf("delivered after restart = %v, want false (no waiter yet)", out["delivered"])
	}
	// R10 (PRD v0.5): the resolution marker must persist with delivered=false
	// AND the answer text, so a reload can rebuild the card as a read-only
	// "answered but not delivered" record instead of dropping the trail.
	_, ring := getJSON(t, ts.URL+"/api/events", testToken)
	var resolved map[string]any
	for _, raw := range ring["events"].([]any) {
		e := raw.(map[string]any)
		if e["type"] == "clarification_resolved" {
			resolved = e
		}
	}
	if resolved == nil {
		t.Fatal("clarification_resolved UIEvent missing from /api/events after restart answer")
	}
	payload, _ := resolved["payload"].(map[string]any)
	if payload["requestId"] != reqID {
		t.Fatalf("resolved payload requestId = %v, want %q", payload["requestId"], reqID)
	}
	if payload["delivered"] != false {
		t.Fatalf("resolved payload delivered = %v, want false", payload["delivered"])
	}
	if payload["answer"] != "备份后继续" {
		t.Fatalf("resolved payload answer = %v, want the recorded answer text", payload["answer"])
	}
}
