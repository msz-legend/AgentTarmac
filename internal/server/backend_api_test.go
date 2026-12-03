package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/rules"
)

// csvRowsNoBOM asserts the Excel-friendly UTF-8 BOM and returns parsed rows.
func csvRowsNoBOM(t *testing.T, raw []byte) [][]string {
	t.Helper()
	if !bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Fatalf("CSV missing UTF-8 BOM: %q", raw[:min(len(raw), 16)])
	}
	rows, err := csv.NewReader(bytes.NewReader(raw[3:])).ReadAll()
	if err != nil {
		t.Fatalf("parse CSV: %v", err)
	}
	return rows
}

// apiRequest is a small authenticated HTTP helper for methods the older test
// helpers don't cover (PUT/DELETE/GET with custom headers).
func apiRequest(t *testing.T, method, url, idemKey string, body any) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal body: %v", err)
		}
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, url, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Authorization", "Bearer "+testToken)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	resp.Body.Close()
	return resp, raw
}

func apiJSON(t *testing.T, method, url, idemKey string, body any) (*http.Response, map[string]any) {
	t.Helper()
	resp, raw := apiRequest(t, method, url, idemKey, body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("decode %s: %v (%s)", url, err, raw)
	}
	return resp, out
}

func readWS(t *testing.T, conn *websocket.Conn) map[string]any {
	t.Helper()
	conn.SetReadDeadline(time.Now().Add(5 * time.Second))
	_, raw, err := conn.ReadMessage()
	if err != nil {
		t.Fatalf("read ws: %v", err)
	}
	var evt map[string]any
	if err := json.Unmarshal(raw, &evt); err != nil {
		t.Fatalf("unmarshal ws: %v (%s)", err, raw)
	}
	return evt
}

func waitWS(t *testing.T, conn *websocket.Conn, typ string) map[string]any {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		evt := readWS(t, conn)
		if evt["type"] == typ {
			return evt
		}
	}
	t.Fatalf("timeout waiting for WS event %q", typ)
	return nil
}

// TestBridgeSeqAndReplay verifies the global seq, stable event_id and the
// bounded replay buffer, then checks the WS handshake replays before hello.
func TestBridgeSeqAndReplay(t *testing.T) {
	b := NewBridge(nil)
	b.broadcast(map[string]any{"type": "one", "n": 1})
	b.broadcast(map[string]any{"type": "two", "event_id": "fixed-id", "n": 2})
	if got := b.CurrentSeq(); got != 2 {
		t.Fatalf("CurrentSeq = %d, want 2", got)
	}
	replay := b.ReplaySince(0)
	if len(replay) != 2 {
		t.Fatalf("ReplaySince(0) = %d frames, want 2", len(replay))
	}
	var first, second map[string]any
	_ = json.Unmarshal(replay[0], &first)
	_ = json.Unmarshal(replay[1], &second)
	if first["seq"] != float64(1) || first["event_id"] == nil || first["type"] != "one" {
		t.Fatalf("replay[0] = %v", first)
	}
	if second["seq"] != float64(2) || second["event_id"] != "fixed-id" {
		t.Fatalf("replay[1] = %v", second)
	}
	if got := b.ReplaySince(1); len(got) != 1 || bytes.Contains(got[0], []byte(`"type":"one"`)) {
		t.Fatalf("ReplaySince(1) = %v", got)
	}
	if got := b.ReplaySince(2); len(got) != 0 {
		t.Fatalf("ReplaySince(2) = %v", got)
	}

	ts, bridge, _ := newTestDaemon(t)
	bridge.broadcast(map[string]any{"type": "replay-a"})
	bridge.broadcast(map[string]any{"type": "replay-b"})
	url := "ws" + strings.TrimPrefix(ts.URL, "http") + "/ws?token=" + testToken + "&lastSeq=1"
	conn, _, err := websocket.DefaultDialer.Dial(url, nil)
	if err != nil {
		t.Fatalf("dial replay ws: %v", err)
	}
	defer conn.Close()
	frame := readWS(t, conn)
	if frame["type"] != "replay-b" || frame["seq"] != float64(2) {
		t.Fatalf("first replay frame = %v", frame)
	}
	hello := readWS(t, conn)
	if hello["type"] != "hello" || hello["kind"] != "control" || hello["replayed"] != float64(1) {
		t.Fatalf("replay hello = %v", hello)
	}
	if hello["seq"] != float64(2) || hello["current_seq"] != float64(2) {
		t.Fatalf("hello seq = %v", hello)
	}
	bridge.broadcast(map[string]any{"type": "live"})
	live := readWS(t, conn)
	if live["type"] != "live" || live["seq"] != float64(3) {
		t.Fatalf("live frame = %v", live)
	}
}

// TestIdempotencyReplaysExactResponse checks both a decision POST and a
// memory DELETE: a repeated key returns the identical status/body without
// re-running the mutation.
func TestIdempotencyReplaysExactResponse(t *testing.T) {
	ts, _, store := newTestDaemon(t)
	ctx := context.Background()

	// Seed a pending permission request via the ACP frame API.
	resp := postFrameJSON(t, ts.URL, testToken, "session/new", map[string]any{"sessionId": "idem-1", "cwd": "D:\\x"})
	resp.Body.Close()
	resp = postFrameJSON(t, ts.URL, testToken, "tool_call", map[string]any{
		"sessionId": "idem-1", "toolCallId": "tc-idem", "name": "Bash", "kind": "execute",
		"rawInput": map[string]string{"command": "npm install x"},
	})
	var framed struct {
		Result struct {
			RequestID string `json:"requestId"`
		} `json:"result"`
		Error string `json:"error"`
	}
	rawFrame, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(rawFrame, &framed)
	resp.Body.Close()
	uid := framed.Result.RequestID
	if uid == "" {
		t.Fatalf("no pending request id: status=%d body=%s", resp.StatusCode, rawFrame)
	}

	dURL := ts.URL + "/api/permission-requests/" + uid + "/decision"
	first, firstBody := apiRequest(t, "POST", dURL, "idem-decision-1", map[string]any{"decision": "allow_once"})
	second, secondBody := apiRequest(t, "POST", dURL, "idem-decision-1", map[string]any{"decision": "allow_always"})
	if first.StatusCode != 200 || second.StatusCode != 200 {
		t.Fatalf("decision statuses = %d/%d", first.StatusCode, second.StatusCode)
	}
	if !bytes.Equal(firstBody, secondBody) {
		t.Fatalf("idempotent bodies differ:\n%s\n%s", firstBody, secondBody)
	}
	if second.Header.Get("Idempotent-Replayed") != "true" {
		t.Fatal("replayed decision missing Idempotent-Replayed header")
	}
	// Without a key, the same request still follows original semantics (409).
	third, _ := apiRequest(t, "POST", dURL, "", map[string]any{"decision": "allow_once"})
	if third.StatusCode != http.StatusConflict {
		t.Fatalf("no-header repeat = %d, want 409", third.StatusCode)
	}

	// Memory DELETE: first call mutates, second replays the cached 200.
	if err := store.UpsertApprovalMemory(ctx, &acpclient.ApprovalMemory{
		AgentKind: acpclient.AgentKindClaudeCode, Tool: "Bash", CommandPattern: "npm run x",
		Decision: "allow", Scope: "always", ConfirmCount: 2,
	}); err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	mem, err := store.GetApprovalMemory(ctx, acpclient.AgentKindClaudeCode, "Bash", "npm run x")
	if err != nil || mem == nil {
		t.Fatalf("get seeded memory: %v %v", mem, err)
	}
	mURL := ts.URL + "/api/approval-memory/" + strconv.FormatInt(mem.ID, 10)
	del1, body1 := apiRequest(t, "DELETE", mURL, "idem-delete-1", nil)
	del2, body2 := apiRequest(t, "DELETE", mURL, "idem-delete-1", nil)
	if del1.StatusCode != 200 || del2.StatusCode != 200 || !bytes.Equal(body1, body2) {
		t.Fatalf("delete statuses/bodies = %d/%d %s %s", del1.StatusCode, del2.StatusCode, body1, body2)
	}
	if del2.Header.Get("Idempotent-Replayed") != "true" {
		t.Fatal("replayed delete missing Idempotent-Replayed header")
	}
	if got, err := store.GetApprovalMemory(ctx, acpclient.AgentKindClaudeCode, "Bash", "npm run x"); err != nil || got != nil {
		t.Fatalf("memory still present after delete: %v %v", got, err)
	}
}

// TestRuleEditFilterDeleteAndExport covers the enhanced rule API end to end.
func TestRuleEditFilterDeleteAndExport(t *testing.T) {
	ts, _, store := newTestDaemon(t)
	ctx := context.Background()
	conn, err := dialWS(t, ts, nil, testToken)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	readWS(t, conn) // hello

	if err := store.AddRule(ctx, rules.Rule{
		ID: "rule-bash", Tool: "Bash", ArgPattern: "npm install", Scope: "always",
		Effect: rules.EffectAllow, AgentKind: acpclient.AgentKindClaudeCode,
	}); err != nil {
		t.Fatalf("seed bash rule: %v", err)
	}
	if err := store.AddRule(ctx, rules.Rule{
		ID: "rule-read", Tool: "Read", ArgPattern: "*.go", Scope: "session",
		Effect: rules.EffectAllow, SessionID: "s-1", AgentKind: acpclient.AgentKindClaudeCode,
	}); err != nil {
		t.Fatalf("seed read rule: %v", err)
	}
	if err := store.UpsertApprovalMemory(ctx, &acpclient.ApprovalMemory{
		AgentKind: acpclient.AgentKindClaudeCode, Tool: "Bash", CommandPattern: "npm install",
		Decision: "allow", Scope: "always", ConfirmCount: 3,
	}); err != nil {
		t.Fatalf("seed rule memory: %v", err)
	}

	_, out := getJSON(t, ts.URL+"/api/rules?tool=Read&agent_kind=claude_code&q=*.go", testToken)
	list := out["rules"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["id"] != "rule-read" {
		t.Fatalf("rule filter = %v", out)
	}
	_, out = getJSON(t, ts.URL+"/api/rules?scope=allow+%C2%B7+always", testToken)
	if got := len(out["rules"].([]any)); got != 1 {
		t.Fatalf("scope label filter = %v", out)
	}

	// Validation: deny is not allowed; session scope requires session_id.
	resp, _ := apiJSON(t, "PUT", ts.URL+"/api/rules/rule-bash", "", map[string]any{"effect": "deny"})
	if resp.StatusCode != 400 {
		t.Fatalf("PUT deny = %d", resp.StatusCode)
	}
	resp, _ = apiJSON(t, "PUT", ts.URL+"/api/rules/rule-bash", "", map[string]any{"scope": "session"})
	if resp.StatusCode != 400 {
		t.Fatalf("PUT session without id = %d", resp.StatusCode)
	}
	resp, _ = apiJSON(t, "PUT", ts.URL+"/api/rules/missing", "", map[string]any{"tool": "X"})
	if resp.StatusCode != 404 {
		t.Fatalf("PUT unknown = %d", resp.StatusCode)
	}

	resp, edited := apiJSON(t, "PUT", ts.URL+"/api/rules/rule-bash", "", map[string]any{
		"tool": "Bash", "arg_pattern": "npm run 构建", "scope": "always", "effect": "allow",
		"agent_kind": "codex", "session_id": "ignored",
	})
	if resp.StatusCode != 200 || edited["arg_pattern"] != "npm run 构建" || edited["agent_kind"] != "codex" {
		t.Fatalf("PUT rule = %d %v", resp.StatusCode, edited)
	}
	chg := waitWS(t, conn, "rules.changed")
	if chg["id"] != "rule-bash" || chg["seq"] == nil {
		t.Fatalf("rules.changed = %v", chg)
	}
	oldMem, err := store.GetApprovalMemory(ctx, acpclient.AgentKindClaudeCode, "Bash", "npm install")
	if err != nil || oldMem != nil {
		t.Fatalf("old memory key survived edit: %v %v", oldMem, err)
	}
	newMem, err := store.GetApprovalMemory(ctx, "codex", "Bash", "npm run 构建")
	if err != nil || newMem == nil || newMem.ConfirmCount != 3 {
		t.Fatalf("new memory key missing: %v %v", newMem, err)
	}
	gotRule, err := store.GetRule(ctx, "rule-bash")
	if err != nil || gotRule.SessionID != "" || gotRule.AgentKind != "codex" {
		t.Fatalf("edited rule = %v %v", gotRule, err)
	}

	// CSV export reuses the same view and filters.
	resp, raw := apiRequest(t, "GET", ts.URL+"/api/rules/export?format=csv&tool=Bash", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("rules export headers = %d %v", resp.StatusCode, resp.Header)
	}
	rows := csvRowsNoBOM(t, raw)
	if len(rows) != 2 || rows[0][0] != "id" || rows[1][1] != "Bash" || rows[1][2] != "npm run 构建" {
		t.Fatalf("rules CSV = %s", raw)
	}
	// JSON export must not be polluted by the Excel-only BOM.
	_, jsonRaw := apiRequest(t, "GET", ts.URL+"/api/rules/export?format=json", "", nil)
	if bytes.HasPrefix(jsonRaw, []byte{0xEF, 0xBB, 0xBF}) || !bytes.Contains(jsonRaw, []byte("npm run 构建")) {
		t.Fatalf("rules JSON export = %s", jsonRaw)
	}

	// DELETE with an idempotency key: second call replays the same response.
	u := ts.URL + "/api/rules/rule-read"
	del1, b1 := apiRequest(t, "DELETE", u, "rule-del-1", nil)
	del2, b2 := apiRequest(t, "DELETE", u, "rule-del-1", nil)
	if del1.StatusCode != 200 || del2.StatusCode != 200 || !bytes.Equal(b1, b2) {
		t.Fatalf("rule delete = %d/%d %s %s", del1.StatusCode, del2.StatusCode, b1, b2)
	}
	if _, err := store.GetRule(ctx, "rule-read"); err == nil {
		t.Fatal("rule still present after delete")
	}
}

// TestApprovalMemoryEditFilterExportAndApprovals covers memory management
// filters, edit, broadcast, export and structured /api/approvals filtering.
func TestApprovalMemoryEditFilterExportAndApprovals(t *testing.T) {
	ts, _, store := newTestDaemon(t)
	ctx := context.Background()
	conn, err := dialWS(t, ts, nil, testToken)
	if err != nil {
		t.Fatalf("dial ws: %v", err)
	}
	readWS(t, conn) // hello

	memories := []acpclient.ApprovalMemory{
		{AgentKind: acpclient.AgentKindClaudeCode, Tool: "Bash", CommandPattern: "npm i", Decision: "allow", Scope: "always", ConfirmCount: 2},
		{AgentKind: acpclient.AgentKindClaudeCode, Tool: "Read", CommandPattern: "secret.go", Decision: "deny", Scope: "always", ConfirmCount: 0},
	}
	for i := range memories {
		if err := store.UpsertApprovalMemory(ctx, &memories[i]); err != nil {
			t.Fatalf("seed memory %d: %v", i, err)
		}
	}
	_, out := getJSON(t, ts.URL+"/api/approval-memory?tool=Read&decision=deny&q=secret", testToken)
	list := out["approvalMemory"].([]any)
	if len(list) != 1 || list[0].(map[string]any)["tool"] != "Read" {
		t.Fatalf("memory filter = %v", out)
	}
	id := int64(list[0].(map[string]any)["id"].(float64))

	resp, edited := apiJSON(t, "PUT", ts.URL+"/api/approval-memory/"+strconv.FormatInt(id, 10), "", map[string]any{
		"agentKind": "codex", "tool": "Read", "commandPattern": "中文*.env", "decision": "allow",
		"scope": "session", "confirmCount": 4,
	})
	if resp.StatusCode != 200 || edited["commandPattern"] != "中文*.env" || edited["confirmCount"] != float64(4) {
		t.Fatalf("PUT memory = %d %v", resp.StatusCode, edited)
	}
	chg := waitWS(t, conn, "approval-memory.changed")
	if chg["id"] == nil || chg["seq"] == nil {
		t.Fatalf("approval-memory.changed = %v", chg)
	}
	got, err := store.GetApprovalMemoryByID(ctx, id)
	if err != nil || got.AgentKind != "codex" || got.Scope != "session" || got.ConfirmCount != 4 {
		t.Fatalf("edited memory = %v %v", got, err)
	}

	resp, raw := apiRequest(t, "GET", ts.URL+"/api/approval-memory/export?format=csv&tool=Read", "", nil)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Disposition"), "attachment") {
		t.Fatalf("memory export headers = %d %v", resp.StatusCode, resp.Header)
	}
	rows := csvRowsNoBOM(t, raw)
	if len(rows) != 2 || rows[1][3] != "中文*.env" {
		t.Fatalf("memory CSV = %s", raw)
	}
	_, jsonRaw := apiRequest(t, "GET", ts.URL+"/api/approval-memory/export?format=json&tool=Read", "", nil)
	if bytes.HasPrefix(jsonRaw, []byte{0xEF, 0xBB, 0xBF}) || !bytes.Contains(jsonRaw, []byte("中文*.env")) {
		t.Fatalf("memory JSON export = %s", jsonRaw)
	}

	if err := store.InsertApproval(ctx, &acpclient.ApprovalRecord{
		SessionID: "s-1", Decision: "allow", DecisionBy: "user", Notes: "note-allow",
	}); err != nil {
		t.Fatalf("seed approval: %v", err)
	}
	if err := store.InsertApproval(ctx, &acpclient.ApprovalRecord{
		SessionID: "s-2", Decision: "deny", DecisionBy: "system", Notes: "note-deny",
	}); err != nil {
		t.Fatalf("seed approval: %v", err)
	}
	_, appr := getJSON(t, ts.URL+"/api/approvals?limit=10&type=system&decision=deny&q=note", testToken)
	items := appr["approvals"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["type"] != "system" || items[0].(map[string]any)["decision"] != "deny" {
		t.Fatalf("approvals filter = %v", appr)
	}
	if _, ok := items[0].(map[string]any)["permissionRequestId"]; !ok {
		t.Fatalf("approval view not structured: %v", items[0])
	}
}
