package tasks

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
)

// TestFakeACPAdapterHelper is not a real test: it is the helper-process body
// for a scripted ACP stdio agent (go test helper pattern). The pump tests
// re-exec this test binary with AGENTHUB_FAKE_ACP_* env vars, giving a
// dependency-free fake adapter over the same stdin/stdout plumbing
// streamACP uses with real adapters.
//
// Scripted behavior (env-tuned):
//   - initialize answers protocolVersion = AGENTHUB_FAKE_ACP_VERSION (2 or 1)
//   - session/resume: echo the requested sessionId, or fail with
//     AGENTHUB_FAKE_ACP_RESUME_ERROR when set (fallback drill)
//   - session/new answers sessionId = ses_fake_new_1
//   - session/prompt emits one agent_message_chunk session/update then the
//     end_turn response
//   - every request is logged to AGENTHUB_FAKE_ACP_LOG as `method\tparams`
func TestFakeACPAdapterHelper(t *testing.T) {
	logPath := os.Getenv("AGENTHUB_FAKE_ACP_LOG")
	if logPath == "" {
		t.Skip("helper process for the ACP pump tests; not meant to run directly")
	}
	version, _ := strconv.Atoi(firstNonEmptyStr(os.Getenv("AGENTHUB_FAKE_ACP_VERSION"), "2"))
	resumeErr, _ := strconv.Atoi(os.Getenv("AGENTHUB_FAKE_ACP_RESUME_ERROR"))

	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	enc := json.NewEncoder(out)
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg jsonrpcMessage
		if json.Unmarshal([]byte(line), &msg) != nil || msg.ID == nil || msg.Method == "" {
			continue // notifications / malformed lines are not part of the script
		}
		appendFakeACPLog(logPath, msg.Method, msg.Params)
		var params struct {
			SessionID string `json:"sessionId"`
		}
		_ = json.Unmarshal(msg.Params, &params)
		reply := func(result any) {
			_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": *msg.ID, "result": result})
			_ = out.Flush()
		}
		fail := func(code int, message string) {
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "id": *msg.ID,
				"error": map[string]any{"code": code, "message": message},
			})
			_ = out.Flush()
		}
		switch msg.Method {
		case "initialize":
			reply(map[string]any{"protocolVersion": version})
		case "session/resume":
			if resumeErr != 0 {
				fail(resumeErr, "resume unsupported")
			} else {
				reply(map[string]any{"sessionId": params.SessionID})
			}
		case "session/new":
			reply(map[string]any{"sessionId": "ses_fake_new_1"})
		case "session/prompt":
			_ = enc.Encode(map[string]any{
				"jsonrpc": "2.0", "method": "session/update",
				"params": map[string]any{
					"sessionId": params.SessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": "fake done"},
					},
				},
			})
			_ = out.Flush()
			reply(map[string]any{"stopReason": "end_turn"})
		default:
			reply(map[string]any{})
		}
	}
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func appendFakeACPLog(logPath, method string, params json.RawMessage) {
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write([]byte(method + "\t" + string(params) + "\n"))
}

// fakeACPLog is the parsed request log of one fake adapter run.
type fakeACPLog struct {
	method string
	params string
}

func readFakeACPLog(t *testing.T, path string) []fakeACPLog {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read fake adapter log: %v", err)
	}
	var out []fakeACPLog
	for _, line := range strings.Split(string(raw), "\n") {
		if line == "" {
			continue
		}
		method, params, _ := strings.Cut(line, "\t")
		out = append(out, fakeACPLog{method: method, params: params})
	}
	return out
}

// startFakeACP spawns this test binary as the scripted adapter. version is
// the negotiated protocolVersion the fake answers initialize with;
// resumeErr (0 = none) is the JSON-RPC error code served for session/resume.
func startFakeACP(t *testing.T, version, resumeErr int) (logPath string, cmd *exec.Cmd) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	logPath = filepath.Join(t.TempDir(), "fake-acp-requests.log")
	cmd = exec.Command(exe, "-test.run=^TestFakeACPAdapterHelper$")
	cmd.Env = append(os.Environ(),
		"AGENTHUB_FAKE_ACP_LOG="+logPath,
		"AGENTHUB_FAKE_ACP_VERSION="+strconv.Itoa(version),
		"AGENTHUB_FAKE_ACP_RESUME_ERROR="+strconv.Itoa(resumeErr),
	)
	cmd.Stderr = os.Stderr
	return logPath, cmd
}

func assertMethodAbsent(t *testing.T, reqs []fakeACPLog, method string) {
	t.Helper()
	for _, r := range reqs {
		if r.method == method {
			t.Fatalf("fake adapter saw unexpected %s request (all: %v)", method, methods(reqs))
		}
	}
}

func methods(reqs []fakeACPLog) []string {
	out := make([]string, 0, len(reqs))
	for _, r := range reqs {
		out = append(out, r.method)
	}
	return out
}

// A v2 agent (claude-agent-acp / codex-acp) with a recorded agent session id
// must be resumed via session/resume — no session/new, protocol proposed at
// v2, and the recorded id kept.
func TestACPPumpResumesV2Session(t *testing.T) {
	store := newMemStore()
	store.sessions["sess-acp"] = &acpclient.Session{
		ID: "sess-acp", AgentKind: acpclient.AgentKindClaudeCode, AgentSessionID: "ses_agent_prev",
	}
	q := New(store, &eventLog{}, nullDispatch{}, 1)

	logPath, cmd := startFakeACP(t, 2, 0)
	cwd := t.TempDir()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := q.streamACP(ctx, &acpclient.Task{
		ID: "task_acp", AgentKind: acpclient.AgentKindClaudeCode, CWD: cwd, Prompt: "second turn",
	}, "sess-acp", cmd)
	if err != nil {
		t.Fatalf("streamACP: %v", err)
	}

	reqs := readFakeACPLog(t, logPath)
	var initParams struct {
		ProtocolVersion int `json:"protocolVersion"`
	}
	foundInit := false
	for _, r := range reqs {
		if r.method == "initialize" {
			if err := json.Unmarshal([]byte(r.params), &initParams); err != nil {
				t.Fatalf("parse initialize params %s: %v", r.params, err)
			}
			foundInit = true
		}
	}
	if !foundInit || initParams.ProtocolVersion != 2 {
		t.Errorf("initialize proposed %d (found=%v), want 2", initParams.ProtocolVersion, foundInit)
	}
	var resumeParams struct {
		SessionID  string `json:"sessionId"`
		CWD        string `json:"cwd"`
		MCPServers []any  `json:"mcpServers"`
	}
	foundResume := false
	for _, r := range reqs {
		if r.method == "session/resume" {
			if err := json.Unmarshal([]byte(r.params), &resumeParams); err != nil {
				t.Fatalf("parse session/resume params %s: %v", r.params, err)
			}
			foundResume = true
		}
	}
	if !foundResume {
		t.Fatalf("session/resume not attempted (requests: %v)", methods(reqs))
	}
	if resumeParams.SessionID != "ses_agent_prev" || resumeParams.CWD != cwd || len(resumeParams.MCPServers) != 0 {
		t.Errorf("session/resume params = %+v, want recorded id/cwd/empty mcpServers", resumeParams)
	}
	assertMethodAbsent(t, reqs, "session/new")
	sess, _ := store.GetSession(context.Background(), "sess-acp")
	if sess.AgentSessionID != "ses_agent_prev" {
		t.Errorf("AgentSessionID = %q, want the resumed ses_agent_prev", sess.AgentSessionID)
	}
}

// A v1 agent (opencode/hermes) answers initialize with protocolVersion 1:
// the pump must keep the old behavior — always session/new, never resume —
// even when an agent session id is on record.
func TestACPPumpV1AgentNeverResumes(t *testing.T) {
	store := newMemStore()
	store.sessions["sess-v1"] = &acpclient.Session{
		ID: "sess-v1", AgentKind: acpclient.AgentKindOpenCode, AgentSessionID: "ses_agent_prev",
	}
	q := New(store, &eventLog{}, nullDispatch{}, 1)

	logPath, cmd := startFakeACP(t, 1, 0)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := q.streamACP(ctx, &acpclient.Task{
		ID: "task_v1", AgentKind: acpclient.AgentKindOpenCode, CWD: t.TempDir(), Prompt: "follow-up",
	}, "sess-v1", cmd)
	if err != nil {
		t.Fatalf("streamACP: %v", err)
	}

	reqs := readFakeACPLog(t, logPath)
	assertMethodAbsent(t, reqs, "session/resume")
	var newSes string
	for _, r := range reqs {
		if r.method == "session/new" {
			var p struct {
				SessionID string `json:"sessionId"`
			}
			_ = json.Unmarshal([]byte(r.params), &p)
			_ = p // params carry cwd/mcpServers, the id comes from the response
			newSes = "sent"
		}
	}
	if newSes == "" {
		t.Fatalf("session/new not sent (requests: %v)", methods(reqs))
	}
	sess, _ := store.GetSession(context.Background(), "sess-v1")
	if sess.AgentSessionID != "ses_fake_new_1" {
		t.Errorf("AgentSessionID = %q, want the fresh ses_fake_new_1", sess.AgentSessionID)
	}
}

// When a v2 adapter rejects session/resume with method-not-found / invalid
// params / unknown session, the pump falls back to session/new exactly once
// (attempt → error → fresh session, no retry loop).
func TestACPPumpResumeFallsBackToNew(t *testing.T) {
	store := newMemStore()
	store.sessions["sess-fb"] = &acpclient.Session{
		ID: "sess-fb", AgentKind: acpclient.AgentKindCodex, AgentSessionID: "ses_gone",
	}
	q := New(store, &eventLog{}, nullDispatch{}, 1)

	for _, code := range []int{-32601, -32602, -32002} {
		logPath, cmd := startFakeACP(t, 2, code)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		err := q.streamACP(ctx, &acpclient.Task{
			ID: "task_fb", AgentKind: acpclient.AgentKindCodex, CWD: t.TempDir(), Prompt: "retry turn",
		}, "sess-fb", cmd)
		cancel()
		if err != nil {
			t.Fatalf("resume error %d: streamACP: %v", code, err)
		}
		reqs := readFakeACPLog(t, logPath)
		attempts, fresh := 0, 0
		for _, r := range reqs {
			switch r.method {
			case "session/resume":
				attempts++
			case "session/new":
				fresh++
			}
		}
		if attempts != 1 {
			t.Errorf("resume error %d: session/resume attempted %d times, want 1 (requests: %v)", code, attempts, methods(reqs))
		}
		if fresh != 1 {
			t.Errorf("resume error %d: session/new fallback sent %d times, want 1 (requests: %v)", code, fresh, methods(reqs))
		}
	}
	sess, _ := store.GetSession(context.Background(), "sess-fb")
	if sess.AgentSessionID != "ses_fake_new_1" {
		t.Errorf("AgentSessionID = %q, want the fresh ses_fake_new_1", sess.AgentSessionID)
	}
}
