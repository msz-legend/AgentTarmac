package tasks

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
)

type memStore struct {
	mu       sync.Mutex
	tasks    map[string]*acpclient.Task
	sessions map[string]*acpclient.Session
}

func TestHookEnvInjectsToken(t *testing.T) {
	base := []string{"PATH=/bin"}
	got := hookEnv(base, "secret-token")
	if len(got) != 2 || got[0] != "PATH=/bin" || got[1] != "AGENTHUB_TOKEN=secret-token" {
		t.Fatalf("hookEnv = %#v", got)
	}
	if base[0] != "PATH=/bin" || len(base) != 1 {
		t.Fatalf("hookEnv mutated its input: %#v", base)
	}
	if got := hookEnv(base, ""); len(got) != 1 || got[0] != "PATH=/bin" {
		t.Fatalf("hookEnv with empty token = %#v", got)
	}
}

func newMemStore() *memStore {
	return &memStore{tasks: map[string]*acpclient.Task{}, sessions: map[string]*acpclient.Session{}}
}

func (m *memStore) InsertTask(_ context.Context, t *acpclient.Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *t
	m.tasks[t.ID] = &cp
	return nil
}
func (m *memStore) GetTask(_ context.Context, id string) (*acpclient.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.tasks[id]
	if !ok {
		return nil, acpclient.ErrNotFound
	}
	cp := *t
	return &cp, nil
}
func (m *memStore) ListTasks(_ context.Context, state string) ([]*acpclient.Task, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []*acpclient.Task
	for _, t := range m.tasks {
		if state == "" || t.State == state {
			cp := *t
			out = append(out, &cp)
		}
	}
	return out, nil
}
func (m *memStore) QueuedTasks(ctx context.Context) ([]*acpclient.Task, error) {
	return m.ListTasks(ctx, acpclient.TaskQueued)
}
func (m *memStore) UpdateTask(_ context.Context, t *acpclient.Task) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *t
	m.tasks[t.ID] = &cp
	return nil
}
func (m *memStore) CreateSession(_ context.Context, s *acpclient.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *s
	m.sessions[s.ID] = &cp
	return nil
}
func (m *memStore) UpdateSession(_ context.Context, s *acpclient.Session) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := *s
	m.sessions[s.ID] = &cp
	return nil
}
func (m *memStore) GetSession(_ context.Context, id string) (*acpclient.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if sess, ok := m.sessions[id]; ok {
		cp := *sess
		return &cp, nil
	}
	for _, t := range m.tasks {
		if t.SessionID == id {
			return &acpclient.Session{
				ID:        id,
				AgentKind: t.AgentKind,
				CWD:       t.CWD,
				Status:    t.State,
				Origin:    "managed",
				Title:     t.Prompt,
			}, nil
		}
	}
	return nil, acpclient.ErrNotFound
}
func (m *memStore) ListSessions(context.Context) ([]*acpclient.Session, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]*acpclient.Session, 0, len(m.sessions))
	for _, s := range m.sessions {
		cp := *s
		out = append(out, &cp)
	}
	return out, nil
}

type eventLog struct {
	mu     sync.Mutex
	events []string
}

func (e *eventLog) TaskEvent(taskID, action, sessionID, agentKind, title, errText string) {
	e.mu.Lock()
	e.events = append(e.events, action+"|"+taskID)
	e.mu.Unlock()
}

func (e *eventLog) has(action string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	for _, ev := range e.events {
		if ev == action || len(ev) > len(action) && ev[:len(action)] == action {
			return true
		}
	}
	return false
}

type nullDispatch struct{}

func (nullDispatch) Dispatch(agentKind, method string, params json.RawMessage) error { return nil }

// fake agent: a .cmd emitting one tool frame + exiting 0 (portable on
// Windows CI boxes without claude/codex installed).
func fakeAgentScript(t *testing.T) string {
	t.Helper()
	script := filepath.Join(t.TempDir(), "fake-agent.cmd")
	content := "@echo off\r\n" +
		"echo {\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"id\":\"t1\",\"name\":\"Bash\",\"input\":{\"command\":\"git status\"}}]}}\r\n" +
		"echo {\"type\":\"result\",\"subtype\":\"success\"}\r\n"
	if err := os.WriteFile(script, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// Attached sessions have no task row to settle; a daemon restart used to
// leave them "running" forever (PM-REVIEW 2026-11-17 P0-2).
func TestRecoverOrphansSettlesStaleAttachedSession(t *testing.T) {
	store := newMemStore()
	now := time.Now()
	store.sessions["s-old"] = &acpclient.Session{ID: "s-old", Status: acpclient.StatusRunning, Origin: acpclient.OriginAttached, UpdatedAt: now.Add(-48 * time.Hour).Unix()}
	store.sessions["s-live"] = &acpclient.Session{ID: "s-live", Status: acpclient.StatusRunning, Origin: acpclient.OriginAttached, UpdatedAt: now.Unix()}
	q := New(store, &eventLog{}, nullDispatch{}, "", 1)
	q.recoverOrphans()
	old, err := store.GetSession(context.Background(), "s-old")
	if err != nil || !old.IsTerminal || old.Status != acpclient.StatusFailed {
		t.Fatalf("stale attached session not settled: %+v, err=%v", old, err)
	}
	live, _ := store.GetSession(context.Background(), "s-live")
	if live.IsTerminal {
		t.Fatal("recently active attached session was wrongly settled")
	}
}

// truncate must cut on rune boundaries: byte slicing produced U+FFFD in
// Chinese task titles (PM-REVIEW 2026-11-17 P1-6).
func TestTruncateRuneSafe(t *testing.T) {
	got := truncate("派发已验证正确执行", 4)
	if got != "派发已验…" {
		t.Fatalf("truncate = %q, want %q", got, "派发已验…")
	}
	if n := len([]rune(got)); n != 5 {
		t.Fatalf("truncate produced %d runes, want 5", n)
	}
	if keep := truncate("短文本", 80); keep != "短文本" {
		t.Fatalf("short text changed: %q", keep)
	}
}

func TestTaskQueueEndToEnd(t *testing.T) {
	store := newMemStore()
	events := &eventLog{}
	q := New(store, events, nullDispatch{}, "", 1)
	fake := fakeAgentScript(t)
	q.SetSpawner(func(ctx context.Context, t *acpclient.Task, sessionID string) (*exec.Cmd, string, error) {
		return exec.Command("cmd", "/c", fake), "", nil
	})

	ctx := context.Background()
	task, err := q.Enqueue(ctx, acpclient.AgentKindClaudeCode, t.TempDir(), "跑一遍构建")
	if err != nil {
		t.Fatalf("enqueue: %v", err)
	}

	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		fresh, _ := store.GetTask(ctx, task.ID)
		if fresh != nil && fresh.State == acpclient.TaskFinished {
			break
		}
		if fresh != nil && fresh.State == acpclient.TaskFailed {
			t.Fatalf("task failed: %s", fresh.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
	fresh, _ := store.GetTask(ctx, task.ID)
	if fresh == nil || fresh.State != acpclient.TaskFinished {
		t.Fatalf("task not finished: %+v", fresh)
	}
	if fresh.SessionID == "" {
		t.Fatal("managed session not linked")
	}
	for _, want := range []string{"queued", "started", "finished"} {
		if !events.has(want) {
			t.Errorf("task event %q missing (events: %v)", want, events.events)
		}
	}
}

func TestTaskPauseBlocksDispatch(t *testing.T) {
	store := newMemStore()
	events := &eventLog{}
	q := New(store, events, nullDispatch{}, "", 1)
	q.SetSpawner(func(ctx context.Context, t *acpclient.Task, sessionID string) (*exec.Cmd, string, error) {
		return exec.Command("cmd", "/c", "exit", "1"), "", nil // fails → retry
	})
	q.Pause()
	ctx := context.Background()
	if _, err := q.Enqueue(ctx, acpclient.AgentKindClaudeCode, ".", "paused work"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(500 * time.Millisecond)
	fresh, _ := store.ListTasks(ctx, acpclient.TaskQueued)
	if len(fresh) != 1 || fresh[0].State != acpclient.TaskQueued {
		t.Fatalf("paused queue dispatched anyway: %+v", fresh)
	}
	q.Resume()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		all, _ := store.ListTasks(ctx, "")
		if len(all) > 0 && all[0].State != acpclient.TaskQueued {
			return // dispatched after resume
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("resume did not dispatch")
}
