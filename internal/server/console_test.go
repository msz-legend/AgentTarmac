package server

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/rules"
)

// postFrameJSON is a tiny helper: post one frame and return the HTTP response.
func postFrameJSON(t *testing.T, tsURL, token, method string, params any) *http.Response {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"method": method, "params": params})
	req, err := http.NewRequest("POST", tsURL+"/acp/frame", strings.NewReader(string(body)))
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("POST frame: %v", err)
	}
	return resp
}

// TestConsoleDataEndpoints walks the console contract (UI 稿 §12.3 adapted):
// /api/events ring, /api/agents, /api/rules alias over approval memory and
// /api/notify/status.
func TestConsoleDataEndpoints(t *testing.T) {
	ts, bridge, store := newTestDaemon(t)
	ctx := context.Background()

	// Seed: one session, one gated tool call (pending approval), one decision.
	if resp := postFrameJSON(t, ts.URL, testToken, "session/new",
		map[string]any{"sessionId": "c1", "cwd": "D:\\x", "configOptions": map[string]string{}}); resp.StatusCode != 200 {
		t.Fatalf("session/new = %d", resp.StatusCode)
	}
	if err := store.InsertTask(ctx, &acpclient.Task{
		ID: "task_ctx1", AgentKind: acpclient.AgentKindClaudeCode, CWD: "D:\\x",
		Prompt: "请安装依赖并跑测试", State: acpclient.TaskRunning, SessionID: "c1",
		CreatedAt: time.Now().Unix(),
	}); err != nil {
		t.Fatalf("seed task: %v", err)
	}
	resp := postFrameJSON(t, ts.URL, testToken, "tool_call",
		map[string]any{"sessionId": "c1", "toolCallId": "tc1", "name": "Bash", "kind": "execute",
			"rawInput": map[string]string{"command": "npm install x"}})
	if resp.StatusCode != 200 {
		t.Fatalf("tool_call = %d", resp.StatusCode)
	}
	var frameResp struct {
		Result struct {
			RequestID string `json:"requestId"`
		} `json:"result"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&frameResp)
	resp.Body.Close()
	uid := frameResp.Result.RequestID
	if uid == "" {
		t.Fatal("tool_call returned no requestId")
	}

	// /api/agents lists the registered kinds (the test daemon registers
	// claude_code only; the real daemon also registers codex).
	_, agents := getJSON(t, ts.URL+"/api/agents", testToken)
	list := agents["agents"].([]any)
	if len(list) != 1 {
		t.Fatalf("agents = %v", agents)
	}
	// #17: instance_id is the real hub identity when a pairing store is bound,
	// and the "hub" fallback otherwise; either way it must be a non-empty string.
	if a0 := list[0].(map[string]any); a0["kind"] != acpclient.AgentKindClaudeCode || a0["instance_id"] == "" || a0["instance_id"] == nil {
		t.Fatalf("agent shape: %v", a0)
	}

	// /api/events carries the permission_request and the session status.
	_, events := getJSON(t, ts.URL+"/api/events", testToken)
	evs := events["events"].([]any)
	if len(evs) == 0 {
		t.Fatal("event ring empty")
	}
	var sawPermReq bool
	for _, raw := range evs {
		e := raw.(map[string]any)
		if e["type"] == "permission_request" && e["payload"].(map[string]any)["tool"] == "Bash" {
			sawPermReq = true
			p := e["payload"].(map[string]any)
			if p["question"] != "请安装依赖并跑测试" || p["task_id"] != "task_ctx1" {
				t.Errorf("permission_request context: %v", p)
			}
			if opts, ok := p["options"].([]any); !ok || len(opts) == 0 {
				t.Errorf("permission_request options missing: %v", p)
			}
		}
	}
	if !sawPermReq {
		t.Error("permission_request event missing from ring")
	}

	// /api/rules reflects the policy rule table (PRD F3); deleting via
	// /api/rules works.
	if err := store.AddRule(ctx, rules.Rule{
		ID: "rule_test1", Tool: "Bash", ArgPattern: "npm install", Scope: "always",
		Effect: rules.EffectAllow, CreatedFrom: "pr_test", AgentKind: acpclient.AgentKindClaudeCode,
	}); err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	_, rules := getJSON(t, ts.URL+"/api/rules", testToken)
	rl := rules["rules"].([]any)
	if len(rl) != 1 {
		t.Fatalf("rules = %v", rules)
	}
	r0 := rl[0].(map[string]any)
	if r0["tool"] != "Bash" || r0["arg_pattern"] != "npm install" || r0["scope"] != "allow · always" {
		t.Fatalf("rule mapping wrong: %v", r0)
	}
	delReq, err := http.NewRequest("DELETE", ts.URL+"/api/rules/"+r0["id"].(string), nil)
	if err != nil {
		t.Fatalf("new delete: %v", err)
	}
	delReq.Header.Set("Authorization", "Bearer "+testToken)
	del, err := http.DefaultClient.Do(delReq)
	if err != nil {
		t.Fatalf("DELETE /api/rules: %v", err)
	}
	del.Body.Close()
	if del.StatusCode != 200 {
		t.Fatalf("DELETE /api/rules = %d", del.StatusCode)
	}
	if remaining, _ := store.ListRules(ctx); len(remaining) != 0 {
		t.Error("rule deletion did not clear the rules table")
	}

	// P1-8: the console can undo a deletion by POSTing the captured view back.
	restoreBody := map[string]any{
		"id": r0["id"], "tool": r0["tool"], "arg_pattern": r0["arg_pattern"],
		"scope": r0["scope"], "effect": r0["effect"], "agent_kind": r0["agent_kind"],
		"created_from": r0["created_from"],
	}
	resp, _ = postJSON(t, ts.URL+"/api/rules", testToken, restoreBody)
	if resp.StatusCode != 200 {
		t.Fatalf("POST /api/rules (restore) = %d", resp.StatusCode)
	}
	if remaining, _ := store.ListRules(ctx); len(remaining) != 1 {
		t.Errorf("rule restore did not re-add the rule")
	}
	// Restoring an id that already exists is a 409.
	var dupResp *http.Response
	dupResp, _ = postJSON(t, ts.URL+"/api/rules", testToken, restoreBody)
	if dupResp.StatusCode != 409 {
		t.Fatalf("duplicate restore = %d, want 409", dupResp.StatusCode)
	}

	// /api/notify/status reports channels; /api/notify/test is 501 without a
	// webhook and consistent when set.
	_, st := getJSON(t, ts.URL+"/api/notify/status", testToken)
	if _, ok := st["feishu"]; !ok {
		t.Fatalf("notify status shape: %v", st)
	}
	respTest, _ := postJSON(t, ts.URL+"/api/notify/test", testToken, map[string]any{})
	if respTest.StatusCode != http.StatusNotImplemented {
		t.Fatalf("notify test without webhook = %d, want 501", respTest.StatusCode)
	}

	// Resolving the request records permission_resolved with spec vocabulary.
	if _, err := bridge.ResolvePermission("", uid, acpclient.PermissionDecision{Decision: acpclient.DecisionAllowOnce}); err != nil {
		t.Fatalf("resolve: %v", err)
	}
	_, events = getJSON(t, ts.URL+"/api/events", testToken)
	evs = events["events"].([]any)
	var sawResolved bool
	for _, raw := range evs {
		e := raw.(map[string]any)
		p, _ := e["payload"].(map[string]any)
		if e["type"] == "permission_resolved" && p["request_id"] == uid {
			sawResolved = true
			if p["outcome"] != "allowed_once" || p["decided_by"] != "hub" || p["rule_scope"] != "none" {
				t.Errorf("permission_resolved vocabulary: %v", p)
			}
		}
	}
	if !sawResolved {
		t.Error("permission_resolved event missing from ring")
	}
}

// TestConsoleEventPagination verifies cursor paging and type filtering on the
// persisted event stream (P1-8).
func TestConsoleEventPagination(t *testing.T) {
	ts, _, store := newTestDaemon(t)
	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		typ := "status"
		if i == 2 {
			typ = "tool_call"
		}
		if err := store.InsertUIEvent(ctx, &acpclient.UIEventRecord{
			Ts:        time.Now().Unix() + int64(i),
			Type:      typ,
			AgentKind: acpclient.AgentKindClaudeCode,
			SessionID: "page-session",
			Payload:   json.RawMessage(`{"payload":{"text":"paging"}}`),
		}); err != nil {
			t.Fatalf("seed event %d: %v", i, err)
		}
	}
	_, first := getJSON(t, ts.URL+"/api/events?limit=1&type=status&session=page-session", testToken)
	evs := first["events"].([]any)
	if len(evs) != 1 {
		t.Fatalf("filtered events = %v", first)
	}
	if evs[0].(map[string]any)["type"] != "status" {
		t.Fatalf("type filter failed: %v", evs[0])
	}
	_, all := getJSON(t, ts.URL+"/api/events?limit=2&session=page-session", testToken)
	if got := len(all["events"].([]any)); got != 2 {
		t.Fatalf("first page size = %d", got)
	}
	cursor, ok := all["next_cursor"].(string)
	if !ok || cursor == "" {
		t.Fatalf("next_cursor missing: %v", all)
	}
	_, second := getJSON(t, ts.URL+"/api/events?limit=2&session=page-session&before="+cursor, testToken)
	if got := len(second["events"].([]any)); got != 1 {
		t.Fatalf("second page size = %d", got)
	}
}

// TestConsoleDecisionDoubleConfirm verifies the console's allowAlways path
// against the daemon's two-step confirmation (decision B).
func TestConsoleDecisionDoubleConfirm(t *testing.T) {
	ts, _, _ := newTestDaemon(t)

	if resp := postFrameJSON(t, ts.URL, testToken, "session/new",
		map[string]any{"sessionId": "c2", "cwd": "D:\\x"}); resp.StatusCode != 200 {
		t.Fatalf("session/new = %d", resp.StatusCode)
	}
	resp := postFrameJSON(t, ts.URL, testToken, "tool_call",
		map[string]any{"sessionId": "c2", "toolCallId": "tc1", "name": "Bash", "kind": "execute",
			"rawInput": map[string]string{"command": "cargo build"}})
	var frameResp struct {
		Result struct {
			RequestID string `json:"requestId"`
		} `json:"result"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&frameResp)
	resp.Body.Close()
	uid := frameResp.Result.RequestID

	// First click: requires confirmation, request stays pending.
	r1, out1 := postJSON(t, ts.URL+"/api/permission-requests/"+uid+"/decision", testToken,
		map[string]any{"decision": "allow_always"})
	if r1.StatusCode != 200 || out1["requiresConfirmation"] != true {
		t.Fatalf("first allow_always: %d %v", r1.StatusCode, out1)
	}
	// Second click with confirm=true: applied.
	r2, out2 := postJSON(t, ts.URL+"/api/permission-requests/"+uid+"/decision", testToken,
		map[string]any{"decision": "allow_always", "confirm": true})
	if r2.StatusCode != 200 || out2["applied"] != true {
		t.Fatalf("second allow_always: %d %v", r2.StatusCode, out2)
	}
	// A repeated click (second tab / delayed double-click) must be idempotent:
	// return the persisted verdict instead of a 500 "already resolved".
	r3, out3 := postJSON(t, ts.URL+"/api/permission-requests/"+uid+"/decision", testToken,
		map[string]any{"decision": "allow_always", "confirm": true})
	if r3.StatusCode != 409 || out3["applied"] != false || out3["alreadyResolved"] != true {
		t.Fatalf("repeated decision: %d %v", r3.StatusCode, out3)
	}
}

// TestConsoleIndexInTestDaemonMakesSureAuthStillApplies: the console page is
// open, but every data API still requires the Bearer token.
func TestConsoleIndexInTestDaemonMakesSureAuthStillApplies(t *testing.T) {
	ts, _, _ := newTestDaemon(t)
	for _, path := range []string{"/api/events", "/api/agents", "/api/rules", "/api/notify/status"} {
		resp, _ := getJSON(t, ts.URL+path, "")
		_ = resp
	}
	// getJSON never returns status; do a raw check here.
	for _, path := range []string{"/api/events", "/api/agents", "/api/rules"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("GET %s without token = %d, want 401", path, resp.StatusCode)
		}
	}
}
