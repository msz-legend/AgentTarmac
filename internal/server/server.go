package server

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/buildinfo"
	"github.com/agenttarmac/agenttarmac/internal/platform"
	"github.com/agenttarmac/agenttarmac/internal/pty"
	"github.com/agenttarmac/agenttarmac/internal/push"
	"github.com/agenttarmac/agenttarmac/internal/runner"
)

// Server is the AgentTarmac daemon: HTTP + WS API with Bearer auth over the ACP
// bridge, plus the embedded Web console (Hub UI).
type Server struct {
	bridge        *Bridge
	store         *acpclient.Store
	token         string
	log           *log.Logger
	notifier      *FeishuNotifier
	wecom         *WecomNotifier
	push          *push.Manager
	runner        *runner.Runner
	tasks         TaskQueue
	platform      platform.Provider
	retentionDays int
	http          *http.Server
	ptySessions   map[string]*pty.Session
	ptyMu         sync.Mutex
	fsBrowser     *fsBrowser
	// Console auth: bootstrap code is one-time; browser tokens are short-lived.
	bootstrapCode   string
	bootstrapHash   string
	// devMode keeps the bootstrap code reusable (dev builds log it on every
	// start and a script may log in more than once). Never set in production.
	devMode         bool
	// devWebDir overrides where dev mode reads the console sources from
	// (default: internal/server/web relative to the working directory).
	devWebDir       string
	consoleSessions map[string]*consoleSession
	sessionsFile    string // empty when the pairing store (data dir) is unbound
	authThrottles   map[string]*authThrottle
	authMu          sync.Mutex
	// Phone thin-client pairing (P1): stable hubID + long-lived pairing secret.
	// pairingDir/hubID are set once at startup; pairingSecret is the plaintext
	// held only in memory (disk stores a SHA-256 hash). lastRotatedHash lets a
	// 401 tell "rebound" from "bad secret".
	pairingDir      string
	hubID           string
	pairingSecret   string
	relayEntry      string
	directEntry     string
	lastRotatedHash string
	// Idempotency cache for a handful of mutating console endpoints. Keyed by
	// Idempotency-Key only (never a token); entries expire after 24h.
	idem   map[string]*idempotencyEntry
	idemMu sync.Mutex
}

//go:embed web
var webFS embed.FS

// NewServer builds the daemon around a bridge and store. token is the Bearer
// credential required on every route except /healthz and the static console.
func NewServer(addr string, bridge *Bridge, store *acpclient.Store, token string, logger *log.Logger) *Server {
	if logger == nil {
		logger = log.Default()
	}
	s := &Server{
		bridge:      bridge,
		store:       store,
		token:       token,
		log:         logger,
		platform:    platform.New(),
		ptySessions: make(map[string]*pty.Session),
		idem:        make(map[string]*idempotencyEntry),
	}
	if bridge != nil {
		bridge.SetStore(store)
		bridge.RehydrateClarifications(context.Background())
	}
	hs := &http.Server{
		Addr:              addr,
		Handler:           s.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	s.http = hs
	bootstrap, err := randomToken(6)
	if err != nil {
		bootstrap = "agenthub-local"
	}
	s.initConsoleAuth(bootstrap)
	return s
}

// SetNotifier attaches a Feishu notifier; permission requests are pushed
// asynchronously from EmitFrame.
func (s *Server) SetNotifier(n *FeishuNotifier) { s.notifier = n }

// SetPush attaches the Web Push manager (PRD F9/M1.5: 关标签页仍可达).
func (s *Server) SetPush(m *push.Manager) { s.push = m }

// SetWecomNotifier attaches the WeCom channel (PRD M2).
func (s *Server) SetWecomNotifier(n *WecomNotifier) { s.wecom = n }

// SetRunner attaches the native session resume runner (PRD F7).
func (s *Server) SetRunner(r *runner.Runner) { s.runner = r }

// TaskQueue is the F6 task surface the server needs (subset of *tasks.Queue).
type TaskQueue interface {
	Enqueue(ctx context.Context, agentKind, cwd, prompt string) (*acpclient.Task, error)
	EnqueueInSession(ctx context.Context, agentKind, cwd, prompt, sessionID string) (*acpclient.Task, error)
	GetTask(ctx context.Context, id string) (*acpclient.Task, error)
	ListTasks(ctx context.Context, state string) ([]*acpclient.Task, error)
	Retry(ctx context.Context, id string) (*acpclient.Task, error)
	Cancel(ctx context.Context, id string) (*acpclient.Task, error)
	Pause()
	Resume()
	Paused() bool
}

// SetTasks attaches the F6 task queue.
func (s *Server) SetTasks(q TaskQueue) { s.tasks = q }

// SetRetention records the session retention policy (settings view, 决策 G).
func (s *Server) SetRetention(days int) { s.retentionDays = days }

// SetFSBrowser attaches the server-side directory browser / recent-CWD memory.
// Called once at daemon boot with the same -data directory as the store.
func (s *Server) SetFSBrowser(dataDir string) {
	s.fsBrowser = newFsBrowser(dataDir)
}

// EmitFrame implements acpclient.Sink: outbound adapter frames are broadcast
// to WS subscribers and recorded into the console event ring. Permission
// requests additionally trigger the Feishu notifier (decision F) when one is
// configured.
func (s *Server) EmitFrame(method string, params json.RawMessage) {
	// Attribute the frame to its agent kind (vibe-trial R4-F2: live frame.out
	// envelopes used to reach the board agent-less, rendering "—" rows).
	var ph struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(params, &ph)
	broadcastParams := params
	if method == "session/request_permission" {
		// The live WS card must carry the same task/session context as the
		// persisted event; otherwise the first approval looks bare until a
		// full reload replays /api/events.
		var p struct {
			SessionID      string `json:"sessionId"`
			RequestID      string `json:"requestId"`
			Name           string `json:"name"`
			Risk           string `json:"risk"`
			CommandPattern string `json:"commandPattern"`
			MainArg        string `json:"mainArg"`
			Reason         string `json:"reason"`
			Options        []struct {
				OptionID string `json:"optionId"`
				Name     string `json:"name"`
				Kind     string `json:"kind"`
			} `json:"options"`
		}
		if json.Unmarshal(params, &p) == nil {
			cmd := p.MainArg
			if cmd == "" {
				cmd = p.CommandPattern
			}
			payload := map[string]any{
				"sessionId": p.SessionID, "requestId": p.RequestID, "name": p.Name,
				"risk": p.Risk, "commandPattern": p.CommandPattern, "mainArg": p.MainArg,
				"reason": p.Reason, "options": p.Options,
			}
			for k, v := range s.bridge.permissionContext(p.SessionID) {
				payload[k] = v
			}
			if payload["question"] == "" || payload["question"] == nil {
				if q, ok := payload["task_prompt"].(string); ok && q != "" {
					payload["question"] = q
				} else if q, ok := payload["session_title"].(string); ok {
					payload["question"] = q
				}
			}
			if raw, err := json.Marshal(payload); err == nil {
				broadcastParams = raw
			}
		}
	}
	s.bridge.broadcast(map[string]any{
		"type":      "frame.out",
		"ts":        time.Now().Unix(),
		"method":    method,
		"params":    broadcastParams,
		"agentKind": s.bridge.agentKindFor(ph.SessionID),
	})
	s.bridge.RecordFrameOut(method, params)
	if method == "session/request_permission" && s.notifier != nil {
		var p struct {
			SessionID      string `json:"sessionId"`
			RequestID      string `json:"requestId"`
			Name           string `json:"name"`
			Risk           string `json:"risk"`
			CommandPattern string `json:"commandPattern"`
			Reason         string `json:"reason"`
		}
		if json.Unmarshal(params, &p) == nil {
			// PRD D17/F9 policy: only HIGH-risk pending approvals go to IM;
			// medium/low stay desktop-only. Delivery is async and never
			// blocks the approval gate.
			if p.Risk == acpclient.RiskHigh {
				go s.notifier.NotifyPermissionRequest(p.SessionID, p.RequestID, p.Name, p.Risk, p.CommandPattern, p.Reason)
			}
		}
	}
	if method == "session/request_permission" && s.wecom != nil {
		var p struct {
			SessionID string `json:"sessionId"`
			Name      string `json:"name"`
			Risk      string `json:"risk"`
			Reason    string `json:"reason"`
		}
		if json.Unmarshal(params, &p) == nil && p.Risk == acpclient.RiskHigh {
			go s.wecom.NotifyPermissionRequest(p.SessionID, p.Name, p.Risk, p.Reason)
		}
	}
	if method == "session/request_permission" && s.push != nil {
		var p struct {
			SessionID string `json:"sessionId"`
			Name      string `json:"name"`
			Risk      string `json:"risk"`
		}
		if json.Unmarshal(params, &p) == nil && p.Risk == acpclient.RiskHigh {
			// PRD F9 acceptance: high-risk approvals reach the operator even
			// with every Hub tab closed (Service Worker + Web Push).
			go s.push.Notify("AgentTarmac · 待放行", labelSnippet(p.Name, p.Risk, p.SessionID), "agenthub:perm:"+p.SessionID)
		}
	}
	if method == "session/update" {
		var p struct {
			SessionID  string `json:"sessionId"`
			Status     string `json:"status"`
			Error      string `json:"error"`
			RequestID  string `json:"requestId"`
			Content    string `json:"content"`
			IsComplete bool   `json:"isComplete"`
		}
		if json.Unmarshal(params, &p) == nil {
			agentKind := s.bridge.agentKindFor(p.SessionID)
			switch {
			case p.Status == acpclient.StatusAwaitingInput:
				// PRD §3.3 path one: the session is waiting for input, so
				// surface a clarification_request with the session context.
				ctx := s.bridge.permissionContext(p.SessionID)
				question := ""
				if q, ok := ctx["question"].(string); ok {
					question = q
				}
				if question == "" {
					if q, ok := ctx["task_prompt"].(string); ok {
						question = q
					} else if q, ok := ctx["session_title"].(string); ok {
						question = q
					}
				}
				cwd, _ := ctx["session_cwd"].(string)
				s.bridge.PublishClarification(p.SessionID, agentKind, p.RequestID, question, cwd)
			case p.Status == acpclient.StatusCompleted || p.Status == acpclient.StatusFailed ||
				p.Status == acpclient.StatusClosed || p.IsComplete:
				status := p.Status
				if status == "" {
					status = acpclient.StatusCompleted
				}
				summary := contentSnippet(p.Content, 120)
				if summary == "" {
					summary = contentSnippet(p.Error, 120)
				}
				s.bridge.PublishSessionEnd(p.SessionID, status, agentKind, summary)
				if p.Status == acpclient.StatusFailed {
					// PRD F9: 任务失败立即推送（IM + push 通道）。
					if s.notifier != nil {
						go s.notifier.NotifySessionFailed(p.SessionID, p.Error)
					}
					if s.wecom != nil {
						go s.wecom.NotifySessionFailed(p.SessionID, p.Error)
					}
					if s.push != nil {
						go s.push.Notify("AgentTarmac · 会话失败", snippet(p.SessionID, p.Error), "agenthub:failed:"+p.SessionID)
					}
				}
			}
		}
	}
}

// labelSnippet builds a notification summary (no command text — PRD F9
// security rule).
func labelSnippet(tool, risk, sessionID string) string {
	s := tool + " · risk:" + risk
	if len(sessionID) > 8 {
		s += " · " + sessionID[:8]
	}
	return s
}

func snippet(sessionID, reason string) string {
	s := sessionID
	if len(s) > 12 {
		s = s[:12]
	}
	if reason != "" {
		s += " · " + reason
	}
	return s
}

// contentSnippet truncates s to max runes with an ellipsis. PRD O7/v0.5:
// session_end notifications must not carry agent output verbatim — the
// summary is capped server-side so every consumer (WS, Web Push, Android
// heads-up) inherits the same bound.
func contentSnippet(s string, max int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= max {
		return string(r)
	}
	return string(r[:max]) + "…"
}

// ListenAndServe runs the daemon until Shutdown is called.
func (s *Server) ListenAndServe() error {
	err := s.http.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// Shutdown gracefully stops the daemon.
func (s *Server) Shutdown() error {
	return s.http.Close()
}

// Addr reports the configured listen address.
func (s *Server) Addr() string { return s.http.Addr }

// Handler assembles the route table (exported for tests).
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", s.handleHealthz)

	mux.HandleFunc("POST /api/auth/session", s.handleConsoleLogin)
	mux.HandleFunc("POST /api/auth/pair", s.handlePair) // pairing secret → console session (unauthenticated by design)
	mux.HandleFunc("POST /api/auth/refresh", s.auth(s.handleConsoleRefresh))
	mux.HandleFunc("POST /api/auth/logout", s.auth(s.handleConsoleLogout))
	mux.HandleFunc("GET /api/pairing/qr", s.auth(s.handlePairingQR))
	// Rebind rotates the long-lived pairing secret: a retried request must not
	// rotate twice and silently strand the phone that already scanned the new
	// QR (vibe-opt #19).
	mux.HandleFunc("POST /api/pairing/rebind", s.auth(s.idempotent(s.handleRebind)))
	mux.HandleFunc("POST /acp/frame", s.auth(s.handleFrame))
	mux.HandleFunc("POST /api/hook/intake", s.auth(s.handleHookIntake))
	mux.HandleFunc("POST /api/agent-requests", s.auth(s.handleAgentRequest))
	mux.HandleFunc("POST /api/agent-requests/{id}/response", s.auth(s.handleAgentResponse))
	mux.HandleFunc("GET /api/sessions", s.auth(s.handleSessions))
	mux.HandleFunc("GET /api/sessions/{id}/export", s.auth(s.handleSessionExport))
	mux.HandleFunc("POST /api/sessions/{id}/fork", s.auth(s.idempotent(s.handleSessionFork)))
	mux.HandleFunc("POST /api/sessions/{id}/continue", s.auth(s.idempotent(s.handleSessionContinue)))
	mux.HandleFunc("POST /api/tasks", s.auth(s.idempotent(s.handleTaskEnqueue)))
	mux.HandleFunc("GET /api/tasks", s.auth(s.handleTaskList))
	mux.HandleFunc("POST /api/tasks/{id}/retry", s.auth(s.idempotent(s.handleTaskRetry)))
	mux.HandleFunc("POST /api/tasks/{id}/cancel", s.auth(s.idempotent(s.handleTaskCancel)))
	mux.HandleFunc("POST /api/tasks/queue/pause", s.auth(s.idempotent(s.handleTaskPause)))
	mux.HandleFunc("POST /api/tasks/queue/resume", s.auth(s.idempotent(s.handleTaskResume)))
	mux.HandleFunc("POST /api/sessions/{id}/terminal", s.auth(s.handleSessionTerminal))
	mux.HandleFunc("GET /api/sessions/{id}/terminal-ws", s.auth(s.handleSessionTerminalWS))
	mux.HandleFunc("GET /api/tool-calls", s.auth(s.handleToolCalls))
	mux.HandleFunc("GET /api/permission-requests", s.auth(s.handlePermissionRequests))
	mux.HandleFunc("POST /api/permission-requests/{id}/decision", s.auth(s.idempotent(s.handlePermissionDecision)))
	mux.HandleFunc("POST /api/clarifications/{id}/answer", s.auth(s.idempotent(s.handleClarificationAnswer)))
	mux.HandleFunc("GET /api/approvals", s.auth(s.handleApprovals))
	mux.HandleFunc("GET /api/approval-memory", s.auth(s.handleApprovalMemory))
	mux.HandleFunc("PUT /api/approval-memory/{id}", s.auth(s.handleUpdateApprovalMemory))
	mux.HandleFunc("DELETE /api/approval-memory/{id}", s.auth(s.idempotent(s.handleDeleteApprovalMemory)))
	mux.HandleFunc("GET /api/approval-memory/export", s.auth(s.handleApprovalMemoryExport))
	mux.HandleFunc("GET /api/notifications", s.auth(s.handleNotifications))

	// Web console data endpoints (UI 稿 §12.3 contract, adapted to this
	// daemon's vocabulary).
	mux.HandleFunc("GET /api/events", s.auth(s.handleEvents))
	mux.HandleFunc("GET /api/agents", s.auth(s.handleAgents))
	// Local Agent config entry point (PRD §3.5): explicit register, no
	// auto-discovery, no process takeover. Writes are idempotency-keyed.
	mux.HandleFunc("GET /api/agent-configs", s.auth(s.handleListAgentConfigs))
	mux.HandleFunc("POST /api/agent-configs", s.auth(s.idempotent(s.handleCreateAgentConfig)))
	mux.HandleFunc("PUT /api/agent-configs/{kind}", s.auth(s.idempotent(s.handleUpdateAgentConfig)))
	mux.HandleFunc("DELETE /api/agent-configs/{kind}", s.auth(s.idempotent(s.handleDeleteAgentConfig)))
	mux.HandleFunc("GET /api/rules", s.auth(s.handleRules))
	mux.HandleFunc("GET /api/rules/export", s.auth(s.handleRulesExport))
	mux.HandleFunc("PUT /api/rules/{id}", s.auth(s.handleUpdateRule))
	mux.HandleFunc("POST /api/rules", s.auth(s.idempotent(s.handleRestoreRule)))
	mux.HandleFunc("DELETE /api/rules/{id}", s.auth(s.idempotent(s.handleDeleteRule)))
	mux.HandleFunc("GET /api/notify/status", s.auth(s.handleNotifyStatus))
	mux.HandleFunc("POST /api/notify/test", s.auth(s.handleNotifyTest))
	mux.HandleFunc("POST /api/push/subscribe", s.auth(s.handlePushSubscribe))
	mux.HandleFunc("GET /sw.js", s.handleSW)
	// Locally vendored terminal assets: no CDN dependency, so the console
	// renders (including the embedded terminal) offline and on mobile.
	mux.HandleFunc("GET /vendor/{name}", s.handleVendor)
	// #1: the console ships as index.html + console.css + console.js.
	mux.HandleFunc("GET /console.css", s.handleWebAsset("console.css"))
	mux.HandleFunc("GET /console.js", s.handleWebAsset("console.js"))
	// #7: machine-readable API description, generated from this route table.
	mux.HandleFunc("GET /openapi.json", s.handleWebAsset("openapi.json"))
	// #1 hot update: dev-only source hash the page polls to reload itself.
	mux.HandleFunc("GET /api/dev/assets", s.handleDevAssets)
	// Some browsers/WebViews still probe /favicon.ico despite the inline data
	// URI in index.html. Serve the same mark so no 404 shows up in the log.
	mux.HandleFunc("GET /favicon.ico", s.handleFavicon)

	// File-system browser for task dispatch working-directory selection
	// (PC + Web). Read-only browse + persistent recent-directory memory.
	mux.HandleFunc("GET /api/fs/roots", s.auth(s.handleFSRoots))
	mux.HandleFunc("GET /api/fs/list", s.auth(s.handleFSList))
	mux.HandleFunc("GET /api/fs/recent", s.auth(s.handleFSRecentList))
	mux.HandleFunc("POST /api/fs/recent", s.auth(s.handleFSRecentAdd))

	mux.HandleFunc("GET /ws", s.auth(s.handleWS))

	// Embedded Web console: the index carries a BOOT injection (token +
	// version) so the operator never pastes credentials; APIs and the WS
	// stream stay Bearer-protected.
	mux.HandleFunc("GET /{$}", s.handleIndex)

	return mux
}

// ------------------------------------------------------------------- routes

func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	// R9 (PRD v0.5): expose the console build version on the unauthenticated
	// health endpoint so the phone shell can detect a stale WebView page after
	// an in-place daemon upgrade (the page's JS cannot know the server moved).
	// Version-string disclosure is accepted: the daemon binds loopback by
	// default and the value reveals no credentials or topology.
	writeJSON(w, http.StatusOK, map[string]any{
		"status":     "ok",
		"agentKinds": s.bridge.AgentKinds(),
		"time":       time.Now().Format(time.RFC3339),
		"version":    Version,
		// Build identity (vibe-opt #2): a phone shell comparing versions can
		// also tell two builds of the same tag apart.
		"commit":    buildinfo.Commit,
		"buildTime": buildinfo.BuildTime,
		"dirty":     buildinfo.Dirty == "true",
	})
}

// handleFrame accepts one inbound ACP frame.
func (s *Server) handleFrame(w http.ResponseWriter, r *http.Request) {
	var f InboundFrame
	if err := json.NewDecoder(r.Body).Decode(&f); err != nil {
		writeError(w, http.StatusBadRequest, "invalid frame body: "+err.Error())
		return
	}
	result, err := s.bridge.DispatchFrame(f)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"method": f.Method,
		"result": result,
	})
}

// handleTaskEnqueue dispatches one managed task (PRD F6: 派发).
func (s *Server) handleTaskEnqueue(w http.ResponseWriter, r *http.Request) {
	if s.tasks == nil {
		writeError(w, http.StatusNotImplemented, "task queue not configured")
		return
	}
	var body struct {
		AgentKind string `json:"agentKind"`
		CWD       string `json:"cwd"`
		Prompt    string `json:"prompt"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	t, err := s.tasks.Enqueue(r.Context(), body.AgentKind, body.CWD, body.Prompt)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// handleTaskList returns the task ledger.
func (s *Server) handleTaskList(w http.ResponseWriter, r *http.Request) {
	if s.tasks == nil {
		writeJSON(w, http.StatusOK, map[string]any{"tasks": []any{}, "paused": false})
		return
	}
	list, err := s.tasks.ListTasks(r.Context(), r.URL.Query().Get("state"))
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	// Empty ledgers must serialize as [] (not null): every client can then
	// iterate the field without a nil check (vibe-opt #16).
	if list == nil {
		list = []*acpclient.Task{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": list, "paused": s.tasks.Paused()})
}

// handleTaskRetry requeues a failed task.
func (s *Server) handleTaskRetry(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Retry(r.Context(), r.PathValue("id"))
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// handleTaskCancel cancels a queued or running task.
func (s *Server) handleTaskCancel(w http.ResponseWriter, r *http.Request) {
	t, err := s.tasks.Cancel(r.Context(), r.PathValue("id"))
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, t)
}

// handleTaskPause pauses queue dispatching (D13: 可暂停续跑).
func (s *Server) handleTaskPause(w http.ResponseWriter, r *http.Request) {
	s.tasks.Pause()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": true})
}

// handleTaskResume re-enables queue dispatching.
func (s *Server) handleTaskResume(w http.ResponseWriter, r *http.Request) {
	s.tasks.Resume()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": false})
}

// handleSessionExport streams one session's archive bundle as a JSON (or
// Markdown, PRD 5.6) download (decision G: 支持导出).
func (s *Server) handleSessionExport(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	bundle, err := s.store.ExportSession(r.Context(), id)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	if r.URL.Query().Get("format") == "md" {
		w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
		w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"agenttarmac-session-%s.md\"", id))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(renderSessionMarkdown(bundle)))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=\"agenttarmac-session-%s.json\"", id))
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(bundle)
}

// renderSessionMarkdown renders the export bundle as a readable Markdown
// transcript (PRD 5.6: 导出 JSON/Markdown).
func renderSessionMarkdown(b *acpclient.SessionExport) string {
	var sb strings.Builder
	s := b.Session
	if s == nil {
		return "# AgentTarmac session export\n\n(empty)\n"
	}
	fmt.Fprintf(&sb, "# 会话 %s\n\n", s.ID)
	fmt.Fprintf(&sb, "- Agent: %s\n- CWD: `%s`\n- 模型: %s (%s)\n- 状态: %s\n- 回合: %d\n- Tokens: 入 %d / 出 %d\n- 标题: %s\n- 来源: %s\n",
		s.AgentKind, s.CWD, s.Model, s.Provider, s.Status, s.Turns, s.InputTokens, s.OutputTokens, s.Title, s.Origin)
	fmt.Fprintf(&sb, "\n## 工具调用\n\n| # | 工具 | 状态 | 风险 | 输入 |\n|---|------|------|------|------|\n")
	for i, tc := range b.ToolCalls {
		in := tc.RawInput
		if len(in) > 200 {
			in = in[:200] + "…"
		}
		fmt.Fprintf(&sb, "| %d | %s | %s | %s | `%s` |\n", i+1, tc.ToolName, tc.ToolStatus, tc.Risk, in)
	}
	fmt.Fprintf(&sb, "\n## 权限请求\n\n| 请求 | 工具 | 风险 | 结果 | 判决 |\n|------|------|------|------|------|\n")
	for _, pr := range b.PermissionRequests {
		fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s |\n", pr.RequestUID, pr.ToolName, pr.Risk, pr.Outcome, pr.OptionID)
	}
	fmt.Fprintf(&sb, "\n## 判决历史\n\n| 判决 | 来源 | 备注 |\n|------|------|------|\n")
	for _, a := range b.Approvals {
		fmt.Fprintf(&sb, "| %s | %s | %s |\n", a.Decision, a.DecisionBy, a.Notes)
	}
	return sb.String()
}

// handleAgentRequest queues a Hub→agent command onto the WS bus; the stdio
// connector forwards it to the connected agent and posts the answer back to
// /api/agent-requests/{id}/response.
func (s *Server) handleAgentRequest(w http.ResponseWriter, r *http.Request) {
	var req AgentRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid agent request body: "+err.Error())
		return
	}
	sent, err := s.bridge.SendAgentRequest(req)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, sent)
}

// handleAgentResponse accepts the connector's answer for a Hub→agent request.
func (s *Server) handleAgentResponse(w http.ResponseWriter, r *http.Request) {
	var resp AgentResponse
	resp.RequestID = r.PathValue("id")
	if resp.RequestID == "" {
		writeError(w, http.StatusBadRequest, "request id is required")
		return
	}
	if err := json.NewDecoder(r.Body).Decode(&resp); err != nil {
		writeError(w, http.StatusBadRequest, "invalid agent response body: "+err.Error())
		return
	}
	s.bridge.ResolveAgentResponse(resp)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleSessions(w http.ResponseWriter, r *http.Request) {
	sessions, err := s.store.ListSessions(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]map[string]any, 0, len(sessions))
	for _, sess := range sessions {
		views = append(views, sessionWithCapabilities(sess))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": views})
}

// sessionWithCapabilities attaches P1-6 action capabilities to a session row
// so the console renders only buttons that will succeed, with the disable
// reason on hover. Fork copies have no connected agent — none of the three
// session actions apply to them.
func sessionWithCapabilities(sess *acpclient.Session) map[string]any {
	raw, _ := json.Marshal(sess)
	var view map[string]any
	_ = json.Unmarshal(raw, &view)
	caps := map[string]any{"continue": true, "fork": true, "terminal": true, "reason": ""}
	if sess.Origin == "fork" {
		caps = map[string]any{"continue": false, "fork": false, "terminal": false,
			"reason": "分叉副本没有接入的 agent，无法继续、再分叉或打开终端"}
	} else {
		if _, ok := nativeResumeCommand(sess.AgentKind, ""); !ok {
			caps["terminal"] = false
			caps["reason"] = "该 Agent 类型无原生交互式恢复命令"
		}
		if why, bad := terminalUnavailable(sess); bad {
			caps["terminal"] = false
			caps["reason"] = why
		}
	}
	view["capabilities"] = caps
	return view
}

func (s *Server) handleToolCalls(w http.ResponseWriter, r *http.Request) {
	sessionID := r.URL.Query().Get("sessionId")
	if sessionID == "" {
		writeError(w, http.StatusBadRequest, "sessionId query parameter is required")
		return
	}
	calls, err := s.store.ListToolCalls(r.Context(), sessionID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"toolCalls": calls})
}

func (s *Server) handlePermissionRequests(w http.ResponseWriter, r *http.Request) {
	outcome := r.URL.Query().Get("outcome")
	reqs, err := s.store.ListPermissionRequests(r.Context(), outcome)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := make([]map[string]any, 0, len(reqs))
	for _, pr := range reqs {
		views = append(views, permissionRequestView(pr))
	}
	writeJSON(w, http.StatusOK, map[string]any{"permissionRequests": views})
}

// permissionRequestView renders a permission_requests row in the same shape
// the live WS event uses (PRD P0-1 DTO parity), decoding the persisted
// options/recent_messages JSON and computing capabilities.deducible server
// side: true when the row carries enough command context for the approval
// desk to offer decisions, false → the card degrades to view-only.
func permissionRequestView(pr *acpclient.PermissionRequest) map[string]any {
	view := map[string]any{
		"id":             pr.ID,
		"requestId":      pr.RequestUID,
		"sessionId":      pr.SessionID,
		"toolCallId":     pr.ToolCallID,
		"toolName":       pr.ToolName,
		"risk":           pr.Risk,
		"commandPattern": pr.CommandPattern,
		"reason":         pr.Reason,
		"outcome":        pr.Outcome,
		"optionId":       pr.OptionID,
		"createdAt":      pr.CreatedAt,
		"decidedAt":      pr.DecidedAt,
		"command":        pr.Command,
		"mainArg":        pr.MainArg,
		"question":       pr.Question,
		"taskPrompt":     pr.TaskPrompt,
		"sessionTitle":   pr.SessionTitle,
		"sessionCwd":     pr.SessionCwd,
		"capabilities":   map[string]any{"deducible": pr.Command != "" || pr.MainArg != ""},
	}
	if pr.OptionsJSON != "" {
		var opts any
		if json.Unmarshal([]byte(pr.OptionsJSON), &opts) == nil {
			view["options"] = opts
		}
	}
	if pr.RecentMessagesJSON != "" {
		var recent any
		if json.Unmarshal([]byte(pr.RecentMessagesJSON), &recent) == nil {
			view["recentMessages"] = recent
		}
	}
	return view
}

// handlePermissionDecision applies a human verdict (decision B) to a pending
// permission request identified by its request UID.
func (s *Server) handlePermissionDecision(w http.ResponseWriter, r *http.Request) {
	uid := r.PathValue("id")
	var dec acpclient.PermissionDecision
	if err := json.NewDecoder(r.Body).Decode(&dec); err != nil {
		writeError(w, http.StatusBadRequest, "invalid decision body: "+err.Error())
		return
	}
	if _, err := acpclient.NormalizeDecision(dec.Decision); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	res, err := s.bridge.ResolvePermission("", uid, dec)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	if res.AlreadyResolved {
		// Second tab / delayed double click: the verdict is persisted, so the
		// client should treat this as "already handled", not a conflict error.
		// The distinction matters after a daemon restart, when the in-memory
		// idempotency cache is empty: a retried request with the same key must
		// still read as a successful replay instead of a 409.
		if r.Header.Get(idempotencyHeader) != "" {
			writeJSON(w, http.StatusOK, res)
			return
		}
		writeJSON(w, http.StatusConflict, res)
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// handleClarificationAnswer accepts a phone/console answer to a
// clarification_request. The answer is broadcast with ResolveAgentResponse
// semantics (agent.response + finished UI event); delivered is true only when
// an online waiter or connector return path exists for the requestId.
func (s *Server) handleClarificationAnswer(w http.ResponseWriter, r *http.Request) {
	requestID := r.PathValue("id")
	var body struct {
		Answer string `json:"answer"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid answer body: "+err.Error())
		return
	}
	answer := strings.TrimSpace(body.Answer)
	if answer == "" {
		writeError(w, http.StatusBadRequest, "answer is required")
		return
	}
	ref, ok := s.bridge.ClarificationRef(requestID)
	if !ok {
		writeError(w, http.StatusNotFound, "unknown clarification request "+requestID)
		return
	}
	delivered := s.bridge.HasClarificationWaiter(requestID)
	s.bridge.ResolveAgentResponse(AgentResponse{
		RequestID: requestID,
		AgentKind: ref.agentKind,
		Result:    mustJSON(map[string]string{"answer": answer}),
		Error:     "",
	})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "delivered": delivered})
}

func (s *Server) handleApprovals(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 100)
	records, err := s.store.ListApprovals(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"approvals": approvalViews(records, r.URL.Query()),
		"limit":     limit,
	})
}

func (s *Server) handleApprovalMemory(w http.ResponseWriter, r *http.Request) {
	mem, err := s.store.ListApprovalMemory(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"approvalMemory": approvalMemoryViews(mem, r.URL.Query())})
}

// handleDeleteApprovalMemory revokes a persisted verdict (Hub UI 撤销 action).
func (s *Server) handleDeleteApprovalMemory(w http.ResponseWriter, r *http.Request) {
	idStr := r.PathValue("id")
	id, err := strconv.ParseInt(idStr, 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid memory id")
		return
	}
	if err := s.store.DeleteApprovalMemory(r.Context(), id); err != nil {
		// Same restart rationale as rule DELETE: a keyed retry may arrive after
		// the in-memory idempotency cache was lost and the row is already gone.
		if errors.Is(err, acpclient.ErrNotFound) && r.Header.Get(idempotencyHeader) != "" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alreadyDeleted": true})
			return
		}
		writeBridgeError(w, err)
		return
	}
	s.broadcastChange("approval-memory.changed", idStr)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleNotifications(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 100)
	records, err := s.store.ListNotifications(r.Context(), limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"notifications": records})
}

// ------------------------------------------------------------------- websocket

var upgrader = websocket.Upgrader{
	// Local-only daemon; token auth is the real boundary.
	CheckOrigin: sameOriginOK, // vibe-trial C1: was `return true` (any Origin)
}

// sameOriginOK is the one WS origin policy for every upgrader (vibe-trial
// C1/C2): browser origins must match the served host verbatim; extra
// origins come from AGENTHUB_WS_ALLOW_ORIGINS (comma separated, host[:port]
// form). Clients without an Origin header (curl, connector, hub-hook) are
// not cross-site by construction and pass.
func sameOriginOK(r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil || u.Host == "" {
		return false
	}
	if strings.EqualFold(u.Host, r.Host) {
		return true
	}
	for _, extra := range strings.Split(os.Getenv("AGENTHUB_WS_ALLOW_ORIGINS"), ",") {
		host := strings.TrimSpace(extra)
		if host == "" {
			continue
		}
		if ex, err := url.Parse(host); err == nil && ex.Host != "" {
			host = ex.Host // allow scheme-ful entries
		}
		if strings.EqualFold(u.Host, host) {
			return true
		}
	}
	return false
}

// frameSeq extracts the seq stamped by Bridge.broadcast. Returns 0 for
// non-broadcast frames (no seq), which are always forwarded.
func frameSeq(raw []byte) uint64 {
	var f struct {
		Seq uint64 `json:"seq"`
	}
	if json.Unmarshal(raw, &f) != nil {
		return 0
	}
	return f.Seq
}

// handleWS streams bridge events (frame.in / frame.out / permission.resolved)
// to Hub UI listeners.
func (s *Server) handleWS(w http.ResponseWriter, r *http.Request) {
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		return // Upgrade already wrote the error
	}
	defer conn.Close()

	events := s.bridge.Subscribe()
	defer s.bridge.Unsubscribe(events)

	// O1 (v0.5): a connector socket announces itself with role=connector&kind=…
	// (see internal/connector/connector.go). While this handler lives the kind
	// counts as connected for the settings-page pill. Display-only.
	if r.URL.Query().Get("role") == "connector" {
		if ck := strings.TrimSpace(r.URL.Query().Get("kind")); ck != "" {
			s.bridge.ConnectorConnected(ck)
			defer s.bridge.ConnectorDisconnected(ck)
		}
	}

	// Reconnect replay: send frames with seq > lastSeq first, then a control
	// hello that tells the client the current watermark. The hello is written
	// directly to the socket (not injected into the events channel) so it can
	// never be mistaken for an ordinary broadcast event.
	var lastSeq uint64
	if raw := r.URL.Query().Get("lastSeq"); raw != "" {
		if n, err := strconv.ParseUint(raw, 10, 64); err == nil {
			lastSeq = n
		}
	}
	replay := s.bridge.ReplaySince(lastSeq)
	for _, frame := range replay {
		if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return
		}
		if err := conn.WriteMessage(websocket.TextMessage, frame); err != nil {
			return
		}
	}
	current := s.bridge.CurrentSeq()
	if hello, err := json.Marshal(map[string]any{
		"type": "hello", "kind": "control", "control": "hello",
		"ts": time.Now().Unix(), "seq": current, "current_seq": current,
		"replayed": len(replay),
	}); err == nil {
		if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return
		}
		if err := conn.WriteMessage(websocket.TextMessage, append(hello, '\n')); err != nil {
			return
		}
	}
	// Frames that landed between Subscribe and the replay snapshot are in
	// both sources; drop the live copy so each seq is delivered once.
	deliveredSeq := current

	done := make(chan struct{})
	go func() {
		defer close(done)
		// Reader: drain client messages (pings/close) so writes can proceed.
		conn.SetReadLimit(1 << 20)
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}()

	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-done:
			return
		case evt := <-events:
			if seq := frameSeq(evt); seq != 0 && seq <= deliveredSeq {
				continue
			}
			if seq := frameSeq(evt); seq > deliveredSeq {
				deliveredSeq = seq
			}
			if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			if err := conn.WriteMessage(websocket.TextMessage, evt); err != nil {
				return
			}
		case <-ticker.C:
			if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
				return
			}
			if err := conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		}
	}
}

// ------------------------------------------------------------------- auth

// auth wraps a handler with Bearer token verification.
func (s *Server) auth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		tok := bearerToken(r)
		if tok == "" {
			writeErrorH(w, http.StatusUnauthorized, "auth_missing", "missing bearer token",
				"Sign in at the console URL (bootstrap code from the daemon log) or send Authorization: Bearer <token>.")
			return
		}
		s.authMu.Lock()
		ok := s.validTokenLocked(tok)
		s.authMu.Unlock()
		if !ok {
			writeErrorH(w, http.StatusUnauthorized, "auth_invalid", "invalid bearer token",
				"The console session may have expired (8h idle / 24h absolute) or the daemon restarted, which invalidates browser sessions. Sign in again.")
			return
		}
		next(w, r)
	}
}

func bearerToken(r *http.Request) string {
	// WS clients cannot always set headers; allow ?token= fallback.
	if h := r.Header.Get("Authorization"); h != "" {
		if len(h) > 7 && strings.EqualFold(h[:7], "bearer ") {
			return strings.TrimSpace(h[7:])
		}
		return ""
	}
	// Query-token fallback is for WS clients only (browsers cannot set
	// headers on WebSocket). On any other endpoint the token must stay in
	// the Authorization header, out of URLs/logs/Referer (vibe-trial C3).
	if q := r.URL.Query().Get("token"); q != "" {
		pt := r.URL.Path
		if pt == "/ws" || strings.HasSuffix(pt, "/terminal-ws") {
			return q
		}
		return ""
	}
	// HttpOnly session cookie (vibe-opt #6): the browser attaches it to WS
	// handshakes automatically, so the console no longer needs the token in
	// the WS URL. SameSite=Strict keeps cross-site requests from riding it.
	if c, err := r.Cookie(consoleCookieName); err == nil && c.Value != "" {
		return c.Value
	}
	return ""
}

// ------------------------------------------------------------- responses

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

// writeErrorC is writeError with a stable machine code (PRD P2-10 ③): the
// console localizes by code instead of pattern-matching English prose.
func writeErrorC(w http.ResponseWriter, status int, code, msg string) {
	writeJSON(w, status, map[string]any{"error": msg, "code": code})
}

// writeErrorH is writeErrorC plus an actionable hint (vibe-opt #18): the
// console shows the hint verbatim under the localized message instead of
// leaving the operator with a bare English error string.
func writeErrorH(w http.ResponseWriter, status int, code, msg, hint string) {
	writeJSON(w, status, map[string]any{"error": msg, "code": code, "hint": hint})
}

// writeBridgeError maps adapter/bridge errors onto HTTP statuses.
func writeBridgeError(w http.ResponseWriter, err error) {
	var undeducible *acpclient.UndeducibleRequestError
	switch {
	case errors.As(err, &undeducible):
		// PRD P0-1 acceptance #2: verdicts on context-less recovered
		// requests are refused, never executed.
		writeJSON(w, http.StatusConflict, map[string]any{
			"code":           "permission_undeducible",
			"error":          err.Error(),
			"requestId":      undeducible.RequestUID,
			"commandPattern": undeducible.CommandPattern,
			"risk":           undeducible.Risk,
		})
	case errors.Is(err, acpclient.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case strings.Contains(err.Error(), "already resolved"), strings.Contains(err.Error(), "already exists"):
		writeError(w, http.StatusConflict, err.Error())
	case strings.Contains(err.Error(), "no adapter registered"):
		writeError(w, http.StatusNotFound, err.Error())
	default:
		writeError(w, http.StatusBadRequest, err.Error())
	}
}

func queryInt(r *http.Request, key string, def int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return def
	}
	n := 0
	if _, err := fmt.Sscanf(v, "%d", &n); err != nil || n <= 0 {
		return def
	}
	return n
}
