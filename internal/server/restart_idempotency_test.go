package server

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/rules"
)

// newRestartedDaemon builds a second daemon over an existing store, which is
// what a process restart looks like to the API: fresh in-memory idempotency
// cache and bridge, but the same durable verdicts.
func newRestartedDaemon(t *testing.T, store *acpclient.Store) *httptest.Server {
	t.Helper()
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
	return ts
}

func apiRequestAt(t *testing.T, method, url, idemKey string, body any) (*http.Response, []byte) {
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

// A client that sent a mutation, lost the response to a daemon restart, and
// retries with the same Idempotency-Key must not get a hard failure and must
// not apply the mutation twice.
func TestIdempotencySurvivesDaemonRestartForVerdict(t *testing.T) {
	ts, _, store := newTestDaemon(t)
	ctx := context.Background()

	// Seed a pending request and resolve it with an idempotency key.
	resp := postFrameJSON(t, ts.URL, testToken, "session/new", map[string]any{"sessionId": "restart-1", "cwd": "D:\\x"})
	resp.Body.Close()
	resp = postFrameJSON(t, ts.URL, testToken, "tool_call", map[string]any{
		"sessionId": "restart-1", "toolCallId": "tc-restart", "name": "Bash", "kind": "execute",
		"rawInput": map[string]string{"command": "npm install x"},
	})
	var framed struct {
		Result struct {
			RequestID string `json:"requestId"`
		} `json:"result"`
	}
	raw, _ := io.ReadAll(resp.Body)
	_ = json.Unmarshal(raw, &framed)
	resp.Body.Close()
	uid := framed.Result.RequestID
	if uid == "" {
		t.Fatalf("no pending request id: %s", raw)
	}

	dURL := ts.URL + "/api/permission-requests/" + uid + "/decision"
	first, firstBody := apiRequestAt(t, "POST", dURL, "restart-decision-1", map[string]any{"decision": "allow_once"})
	if first.StatusCode != 200 {
		t.Fatalf("first decision = %d %s", first.StatusCode, firstBody)
	}

	// Simulate the daemon restart: fresh server, fresh idem cache, same store.
	restarted := newRestartedDaemon(t, store)
	again, againBody := apiRequestAt(t, "POST", restarted.URL+"/api/permission-requests/"+uid+"/decision",
		"restart-decision-1", map[string]any{"decision": "allow_once"})
	if again.StatusCode < 200 || again.StatusCode >= 300 {
		t.Fatalf("replayed decision after restart = %d %s", again.StatusCode, againBody)
	}
	var result struct {
		Applied         bool `json:"applied"`
		AlreadyResolved bool `json:"alreadyResolved"`
	}
	if err := json.Unmarshal(againBody, &result); err != nil {
		t.Fatalf("decode replay: %v", err)
	}
	if result.Applied || !result.AlreadyResolved {
		t.Fatalf("replay re-applied the verdict: %s", againBody)
	}
	// Exactly one persisted decision for the request.
	prs, err := store.ListPermissionRequests(ctx, "")
	if err != nil {
		t.Fatalf("ListPermissionRequests: %v", err)
	}
	if len(prs) != 1 {
		t.Fatalf("permission requests after replay = %d, want 1", len(prs))
	}
}

func TestIdempotencySurvivesDaemonRestartForDelete(t *testing.T) {
	ts, _, store := newTestDaemon(t)
	ctx := context.Background()

	if err := store.AddRule(ctx, rules.Rule{
		ID: "rule-restart", Tool: "Bash", ArgPattern: "npm install x", Scope: "always",
		Effect: rules.EffectAllow, AgentKind: acpclient.AgentKindClaudeCode,
	}); err != nil {
		t.Fatalf("seed rule: %v", err)
	}
	rURL := ts.URL + "/api/rules/rule-restart"
	first, firstBody := apiRequestAt(t, "DELETE", rURL, "restart-delete-1", nil)
	if first.StatusCode != 200 {
		t.Fatalf("first delete = %d %s", first.StatusCode, firstBody)
	}

	restarted := newRestartedDaemon(t, store)
	again, againBody := apiRequestAt(t, "DELETE", restarted.URL+"/api/rules/rule-restart", "restart-delete-1", nil)
	if again.StatusCode < 200 || again.StatusCode >= 300 {
		t.Fatalf("replayed delete after restart = %d %s", again.StatusCode, againBody)
	}
	if got, err := store.GetRule(ctx, "rule-restart"); err == nil || got != nil {
		t.Fatalf("rule present after replay: %v %v", got, err)
	}
	// A genuinely unknown id without an idempotency key still answers 404,
	// so we have not hidden client mistakes behind the idempotent path.
	unknown, _ := apiRequestAt(t, "DELETE", restarted.URL+"/api/rules/rule-never-existed", "", nil)
	if unknown.StatusCode != 404 {
		t.Fatalf("unknown rule with no key = %d, want 404", unknown.StatusCode)
	}
}

func TestIdempotencySurvivesDaemonRestartForMemoryDelete(t *testing.T) {
	ts, _, store := newTestDaemon(t)
	ctx := context.Background()
	if err := store.UpsertApprovalMemory(ctx, &acpclient.ApprovalMemory{
		AgentKind: acpclient.AgentKindClaudeCode, Tool: "Bash", CommandPattern: "npm install x",
		Decision: "allow", Scope: "always", ConfirmCount: 2,
	}); err != nil {
		t.Fatalf("seed memory: %v", err)
	}
	mem, err := store.GetApprovalMemory(ctx, acpclient.AgentKindClaudeCode, "Bash", "npm install x")
	if err != nil || mem == nil {
		t.Fatalf("get memory: %v %v", mem, err)
	}
	mURL := ts.URL + "/api/approval-memory/" + strconv.FormatInt(mem.ID, 10)
	first, firstBody := apiRequestAt(t, "DELETE", mURL, "restart-memory-delete-1", nil)
	if first.StatusCode != 200 {
		t.Fatalf("first memory delete = %d %s", first.StatusCode, firstBody)
	}

	restarted := newRestartedDaemon(t, store)
	again, againBody := apiRequestAt(t, "DELETE", restarted.URL+"/api/approval-memory/"+strconv.FormatInt(mem.ID, 10),
		"restart-memory-delete-1", nil)
	if again.StatusCode < 200 || again.StatusCode >= 300 {
		t.Fatalf("replayed memory delete after restart = %d %s", again.StatusCode, againBody)
	}
}
