package acpclient

import (
	"context"
	"errors"
	"testing"
)

// TestPermissionContextDerivation covers the store-side context builder that
// both the live WS enrichment and the insert-time snapshot share (PRD P0-1):
// session title/cwd, the newest linked task prompt as question, and the
// recent ui_events digest.
func TestPermissionContextDerivation(t *testing.T) {
	dbPath := testDBPath(t)
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	store := NewStore(db)

	if err := store.CreateSession(ctx, &Session{ID: "s1", CWD: "D:/work/demo", Status: StatusActive, Title: "修复登录页"}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := store.InsertTask(ctx, &Task{ID: "t1", AgentKind: "claude_code", CWD: "D:/work/demo", Prompt: "把登录页改成暗色", State: "running", SessionID: "s1"}); err != nil {
		t.Fatalf("InsertTask: %v", err)
	}
	store.InsertUIEvent(ctx, &UIEventRecord{Type: "status", SessionID: "s1", Payload: []byte(`{"content":"正在读取 auth.ts"}`)})
	store.InsertUIEvent(ctx, &UIEventRecord{Type: "tool_call", SessionID: "s1", Payload: []byte(`{"tool":"Bash","action":"approved"}`)})

	got := store.PermissionContext(ctx, "s1")
	if got["session_title"] != "修复登录页" || got["session_cwd"] != "D:/work/demo" {
		t.Fatalf("session context = %v", got)
	}
	if got["question"] != "把登录页改成暗色" || got["task_prompt"] != "把登录页改成暗色" {
		t.Fatalf("task context = %v", got)
	}
	// ListUIEvents is newest-first; recent_messages must replay oldest→newest.
	recent, ok := got["recent_messages"].([]map[string]any)
	if !ok || len(recent) != 2 {
		t.Fatalf("recent_messages = %v", got["recent_messages"])
	}
	if text, _ := recent[1]["text"].(string); text != "tool_call: Bash approved" {
		t.Fatalf("recent[1] = %v", recent[1])
	}

	// Empty session id / missing rows degrade to an empty map, never an error.
	if m := store.PermissionContext(ctx, ""); len(m) != 0 {
		t.Fatalf("empty session context = %v", m)
	}
}

// TestPermissionRequestContextRoundtrip proves migration 0010's columns
// survive the insert/list path (PRD P0-1 acceptance: the rebuilt card carries
// the same context as the live event).
func TestPermissionRequestContextRoundtrip(t *testing.T) {
	dbPath := testDBPath(t)
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	store := NewStore(db)

	if err := store.CreateSession(ctx, &Session{ID: "s1", CWD: ".", Status: StatusActive}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	pr := &PermissionRequest{
		RequestUID: "pr_ctx", SessionID: "s1", ToolName: "Bash", Risk: RiskMedium,
		CommandPattern: "git push*", Reason: "test",
		Command: "git push origin main", MainArg: "git push origin main",
		OptionsJSON:        `[{"optionId":"allow_once","name":"允许","kind":"allow_once"}]`,
		Question:           "要推送 main 吗？",
		TaskPrompt:         "发布 v1.2",
		RecentMessagesJSON: `[{"type":"status","ts":1,"text":"reading repo"}]`,
		SessionTitle:       "发布 v1.2", SessionCwd: "D:/work/api",
	}
	if err := store.InsertPermissionRequest(ctx, pr); err != nil {
		t.Fatalf("InsertPermissionRequest: %v", err)
	}
	got, err := store.GetPermissionRequestByUID(ctx, "pr_ctx")
	if err != nil || got == nil {
		t.Fatalf("GetPermissionRequestByUID: %v %v", got, err)
	}
	if got.Command != pr.Command || got.MainArg != pr.MainArg || got.OptionsJSON != pr.OptionsJSON ||
		got.Question != pr.Question || got.TaskPrompt != pr.TaskPrompt ||
		got.RecentMessagesJSON != pr.RecentMessagesJSON || got.SessionTitle != pr.SessionTitle ||
		got.SessionCwd != pr.SessionCwd {
		t.Fatalf("context roundtrip mismatch:\n got %+v\nwant %+v", got, pr)
	}
	pending, err := store.ListPermissionRequests(ctx, OutcomePending)
	if err != nil || len(pending) != 1 || pending[0].Question != pr.Question {
		t.Fatalf("ListPermissionRequests: %v (n=%d)", err, len(pending))
	}
}

// TestResolveUndeducibleRecoveredRequestLocked covers PRD P0-1 acceptance #2:
// a verdict POSTed for a pending request recovered from DB without command
// context must be refused with UndeducibleRequestError (mapped to 409 by the
// API), never executed.
func TestResolveUndeducibleRecoveredRequestLocked(t *testing.T) {
	dbPath := testDBPath(t)
	db, err := InitDB(dbPath)
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	defer db.Close()
	ctx := context.Background()
	store := NewStore(db)

	if err := store.CreateSession(ctx, &Session{ID: "s1", CWD: ".", Status: StatusActive}); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	// A pre-restart row: pattern only, no command/main_arg snapshot.
	pr := &PermissionRequest{RequestUID: "pr_legacy", SessionID: "s1", ToolName: "Bash", Risk: RiskHigh, CommandPattern: "git push"}
	if err := store.InsertPermissionRequest(ctx, pr); err != nil {
		t.Fatalf("InsertPermissionRequest: %v", err)
	}

	a := &BaseAdapter{kind: AgentKindClaudeCode, store: store, pending: map[string]*pendingPermission{}}
	res, err := a.ResolvePermission("pr_legacy", PermissionDecision{Decision: DecisionAllowOnce})
	if err == nil {
		t.Fatalf("resolve on undeducible row succeeded: %+v", res)
	}
	var ud *UndeducibleRequestError
	if !errors.As(err, &ud) || ud.RequestUID != "pr_legacy" {
		t.Fatalf("error type = %T (%v), want UndeducibleRequestError", err, err)
	}
	// The row must remain pending — no verdict was recorded.
	got, _ := store.GetPermissionRequestByUID(ctx, "pr_legacy")
	if got.Outcome != OutcomePending {
		t.Fatalf("row outcome = %s, want pending", got.Outcome)
	}
}
