package tasks

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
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

// Attached sessions have no task row to settle; a daemon restart used to
// leave them "running" forever (PM-REVIEW 2026-11-17 P0-2).
func TestRecoverOrphansSettlesStaleAttachedSession(t *testing.T) {
	store := newMemStore()
	now := time.Now()
	store.sessions["s-old"] = &acpclient.Session{ID: "s-old", Status: acpclient.StatusRunning, Origin: acpclient.OriginAttached, UpdatedAt: now.Add(-48 * time.Hour).Unix()}
	store.sessions["s-live"] = &acpclient.Session{ID: "s-live", Status: acpclient.StatusRunning, Origin: acpclient.OriginAttached, UpdatedAt: now.Unix()}
	q := New(store, &eventLog{}, nullDispatch{}, 1)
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
	q := New(store, events, nullDispatch{}, 1)
	// Managed agents are ACP adapters now; the fake spawner runs the scripted
	// fake adapter (same helper the pump tests use), so the run exercises the
	// initialize → session/new → session/prompt handshake end-to-end.
	logPath, cmd := startFakeACP(t, 2, 0)
	_ = logPath
	q.SetSpawner(func(ctx context.Context, t *acpclient.Task, sessionID string) (*exec.Cmd, error) {
		return cmd, nil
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
	q := New(store, events, nullDispatch{}, 1)
	q.SetSpawner(func(ctx context.Context, t *acpclient.Task, sessionID string) (*exec.Cmd, error) {
		return exec.Command("cmd", "/c", "exit", "1"), nil // fails → retry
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

// stubDir puts fake adapter executables on PATH so resolveAgentBinary /
// spawnCommand can be exercised without the real adapters installed.
func stubDir(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, name := range names {
		var path string
		if runtime.GOOS == "windows" {
			path = filepath.Join(dir, name+".cmd")
		} else {
			path = filepath.Join(dir, name)
		}
		script := "#!/bin/sh\nexit 0\n"
		if runtime.GOOS == "windows" {
			script = "@echo off\r\nexit /b 0\r\n"
		}
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// Managed agents dispatch via ACP adapters; each kind must resolve to its
// adapter and a missing adapter fails fast with the actionable message.
func TestResolveAgentBinaryACPAdapters(t *testing.T) {
	dir := stubDir(t, "claude-agent-acp", "codex-acp", "opencode", "hermes-acp")
	t.Setenv("PATH", dir)

	mapping := map[string]string{
		acpclient.AgentKindClaudeCode: "claude-agent-acp",
		acpclient.AgentKindCodex:      "codex-acp",
		acpclient.AgentKindOpenCode:   "opencode",
		acpclient.AgentKindHermes:     "hermes-acp",
	}
	for kind, wantAdapter := range mapping {
		got, err := resolveAgentBinary(kind)
		if err != nil {
			t.Fatalf("resolveAgentBinary(%s): %v", kind, err)
		}
		if !strings.Contains(got, wantAdapter) {
			t.Errorf("resolveAgentBinary(%s) = %q, want it to resolve %s", kind, got, wantAdapter)
		}
	}
	if _, err := resolveAgentBinary("gemini"); err == nil {
		t.Error("unknown agent kind must be rejected")
	}

	// Adapter missing from PATH → the actionable ACP error (replaces the old
	// "claude CLI not found" / hub-hook failure modes).
	empty := t.TempDir()
	t.Setenv("PATH", empty)
	_, err := resolveAgentBinary(acpclient.AgentKindClaudeCode)
	if err == nil {
		t.Fatal("missing adapter must fail")
	}
	for _, want := range []string{"managed claude_code", "ACP", "claude-agent-acp"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err.Error(), want)
		}
	}
}

// spawnCommand must produce a bare ACP adapter command: no CLI prompt args,
// no hook injection env, and codex gets its sandboxed approval mode.
func TestSpawnCommandACPEnvAndArgs(t *testing.T) {
	dir := stubDir(t, "claude-agent-acp", "codex-acp", "opencode")
	t.Setenv("PATH", dir)
	// Pollute the host env: scrubbing must be proven against a leaked token,
	// while the ambient Claude config dir is expected to pass through.
	t.Setenv("AGENTHUB_TOKEN", "host-leak-token")
	hostConfig := filepath.Join(t.TempDir(), "host-config")
	t.Setenv("CLAUDE_CONFIG_DIR", hostConfig)

	store := newMemStore()
	q := New(store, &eventLog{}, nullDispatch{}, 1)
	cwd := t.TempDir()

	cases := map[string]struct {
		kind string
	}{
		"claude_code": {kind: acpclient.AgentKindClaudeCode},
		"codex":       {kind: acpclient.AgentKindCodex},
		"opencode":    {kind: acpclient.AgentKindOpenCode},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			cmd, err := q.spawnCommand(context.Background(),
				&acpclient.Task{ID: "task_x", AgentKind: tc.kind, CWD: cwd, Prompt: "随便跑一下"},
				"task-x")
			if err != nil {
				t.Fatalf("spawnCommand(%s): %v", tc.kind, err)
			}
			for _, arg := range cmd.Args[1:] {
				for _, banned := range []string{"--hook", "--resume", "-p", "--output-format"} {
					if arg == banned {
						t.Errorf("spawnCommand(%s) carries banned arg %q (args: %v)", tc.kind, arg, cmd.Args)
					}
				}
			}
			configSeen := false
			for _, e := range cmd.Env {
				if strings.HasPrefix(e, "AGENTHUB_TOKEN=") {
					t.Errorf("spawnCommand(%s) carries AGENTHUB_TOKEN despite polluted host env (hook-era leak)", tc.kind)
				}
				if strings.HasPrefix(e, "CLAUDE_CONFIG_DIR=") {
					configSeen = true
					if e != "CLAUDE_CONFIG_DIR="+hostConfig {
						t.Errorf("spawnCommand(%s) overrides ambient CLAUDE_CONFIG_DIR with %q, want %q", tc.kind, e, "CLAUDE_CONFIG_DIR="+hostConfig)
					}
				}
			}
			if !configSeen {
				t.Errorf("spawnCommand(%s) dropped ambient CLAUDE_CONFIG_DIR, want %q", tc.kind, "CLAUDE_CONFIG_DIR="+hostConfig)
			}
			if cmd.Dir != cwd {
				t.Errorf("spawnCommand(%s) Dir = %q, want %q", tc.kind, cmd.Dir, cwd)
			}
			if cmd.Path == "" {
				t.Fatalf("spawnCommand(%s) produced no binary", tc.kind)
			}
		})
	}

	// codex must select the sandboxed approval mode that emits
	// session/request_permission through the adapter.
	cmd, err := q.spawnCommand(context.Background(),
		&acpclient.Task{ID: "task_x", AgentKind: acpclient.AgentKindCodex, CWD: cwd, Prompt: "p"},
		"task-x")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range cmd.Env {
		if e == "INITIAL_AGENT_MODE=workspace-write" {
			found = true
			break
		}
	}
	if !found {
		t.Errorf("codex cmd.Env missing INITIAL_AGENT_MODE=workspace-write")
	}
}
