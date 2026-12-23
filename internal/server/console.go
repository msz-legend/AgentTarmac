package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/buildinfo"
	"github.com/agenttarmac/agenttarmac/internal/platform"
	"github.com/agenttarmac/agenttarmac/internal/rules"
	"github.com/agenttarmac/agenttarmac/internal/pty"
	"github.com/agenttarmac/agenttarmac/internal/push"
	"github.com/agenttarmac/agenttarmac/internal/runner"

	"github.com/gorilla/websocket"
)

// The web console (UI 稿 v0.4 §11) is a single embedded page. The daemon
// injects window.__TARMAC_BOOT__ (version/WS addr) at serve time. The console
// no longer receives the long-lived API token: it logs in once with the
// one-time bootstrap code printed by the daemon and keeps a short-lived
// session token in sessionStorage. APIs and WS stay Bearer-protected.

var (
	webIndexOnce sync.Once
	webIndexHTML []byte
	// processStart identifies which daemon build/process served the console —
	// an old binary on disk is otherwise indistinguishable from the current
	// source version (PM-REVIEW 2026-11-17 P0-1).
	processStart = time.Now()
)

// handleIndex serves the console with the BOOT injection.
func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	webIndexOnce.Do(func() {
		raw, err := fs.ReadFile(webFS, "web/index.html")
		if err != nil {
			webIndexHTML = []byte("<!doctype html><title>AgentTramac</title><p>console embed error</p>")
			return
		}
		webIndexHTML = raw
	})
	// #1 hot update: in dev mode the HTML comes from disk on every request, so
	// markup edits show up on refresh without a rebuild.
	indexHTML := webIndexHTML
	if s.devMode {
		if raw, _, err := s.readWebFile("index.html"); err == nil {
			indexHTML = raw
		}
	}
	boot, err := json.Marshal(map[string]any{
		"token":        "",
		"authRequired": true,
		"sessionTTL":   int(ConsoleSessionTTL.Seconds()),
		"version":      Version,
		// Build identity next to the version (vibe-opt #2): the settings page
		// shows tag + short commit so two builds of one tag are distinguishable.
		"commit":    buildinfo.ShortCommit(),
		"buildTime": buildinfo.BuildTime,
		"addr":         "ws://" + r.Host + "/ws",
		"startedAt":    processStart.Unix(),
		// #17: real instance identity for agent attributions in the UI.
		"instance": InstanceID(),
		// #1: the page polls /api/dev/assets and reloads on change when true.
		"dev": s.devMode,
	})
	if err != nil {
		boot = []byte(`{"token":"","version":"","addr":""}`)
	}
	html := strings.Replace(string(indexHTML), "/*__BOOT__*/null", string(boot), 1)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	// no-store: the console HTML is rebuilt with every daemon release —
	// browser heuristic caching served a stale page after an upgrade and broke
	// the whole app until a hard refresh. It must never be cached.
	w.Header().Set("Cache-Control", "no-store")
	// CSP (R7-4): single embedded page needs unsafe-inline for script/style,
	// but connections are locked to same-origin (API + WS on the served host).
	// object-src 'none' / frame-ancestors 'none' harden against clickjacking
	// and plugin execution; connect-src is host-relative so alternate -addr
	// deployments stay functional.
	host := r.Host
	scheme := "ws"
	if r.TLS != nil {
		scheme = "wss"
	}
	w.Header().Set("Content-Security-Policy",
		"default-src 'self'; "+
			"script-src 'self' 'unsafe-inline'; "+
			"style-src 'self' 'unsafe-inline'; "+
			"connect-src 'self' "+scheme+"://"+host+"; "+
			"img-src 'self' data:; font-src 'self'; object-src 'none'; "+
			"base-uri 'self'; frame-ancestors 'none'")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(html))
}

// handleEvents serves the in-memory event ring (UI 稿 §11: the console
// replays the feed on load, then follows the live WS).
func (s *Server) handleEvents(w http.ResponseWriter, r *http.Request) {
	// Persisted stream first (vibe-trial B5: history survives restarts);
	// query params: ?limit=N (default 200), ?session=<id> filter.
	limit := queryInt(r, "limit", 200)
	sessionID := r.URL.Query().Get("session")
	eventType := r.URL.Query().Get("type")
	beforeID := parseEventCursor(r.URL.Query().Get("before"))
	if beforeID == 0 {
		beforeID = parseEventCursor(r.URL.Query().Get("cursor"))
	}
	if s.store != nil {
		recs, err := s.store.ListUIEventsPage(r.Context(), limit, sessionID, eventType, beforeID)
		if err == nil && len(recs) > 0 {
			out := make([]UIEvent, 0, len(recs))
			for i := len(recs) - 1; i >= 0; i-- { // oldest first, like the ring
				e := recs[i]
				var env struct {
					Payload map[string]any `json:"payload"`
				}
				_ = json.Unmarshal(e.Payload, &env)
				ui := UIEvent{
					V:         2,
					EventID:   fmt.Sprintf("evt_%d", e.ID),
					TS:        time.Unix(e.Ts, 0).UTC().Format("2006-01-02T15:04:05.000Z07:00"),
					SessionID: e.SessionID,
					Type:      e.Type,
					Payload:   env.Payload,
				}
				if e.AgentKind != "" {
					ui.Agent = &UIEventAgent{Kind: e.AgentKind, Version: Version, InstanceID: InstanceID()}
				}
				out = append(out, ui)
			}
			resp := map[string]any{"events": out}
			if len(recs) >= limit {
				resp["next_cursor"] = fmt.Sprintf("evt_%d", recs[len(recs)-1].ID)
			}
			writeJSON(w, http.StatusOK, resp)
			return
		}
	}
	events := filterUIEvents(s.bridge.UIEvents(), sessionID, eventType, beforeID)
	resp := map[string]any{"events": events}
	if len(events) > 0 && len(events) >= limit {
		if n := parseEventCursor(events[len(events)-1].EventID); n > 0 {
			resp["next_cursor"] = fmt.Sprintf("evt_%d", n)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func parseEventCursor(v string) int64 {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0
	}
	v = strings.TrimPrefix(v, "evt_")
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func filterUIEvents(in []UIEvent, sessionID, eventType string, beforeID int64) []UIEvent {
	if sessionID == "" && eventType == "" && beforeID == 0 {
		return in
	}
	out := make([]UIEvent, 0, len(in))
	for _, e := range in {
		if sessionID != "" && e.SessionID != sessionID {
			continue
		}
		if eventType != "" && e.Type != eventType {
			continue
		}
		if beforeID > 0 && parseEventCursor(e.EventID) >= beforeID {
			continue
		}
		out = append(out, e)
	}
	return out
}

// handleAgents lists the registered agent kinds (roster tile).
func (s *Server) handleAgents(w http.ResponseWriter, r *http.Request) {
	kinds := s.bridge.AgentKinds()
	agents := make([]map[string]any, 0, len(kinds))
	for _, k := range kinds {
		agents = append(agents, map[string]any{
			"kind":        k,
			"version":     Version,
			"instance_id": InstanceID(),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"agents": agents})
}

// agentConfigRoster is the OpenRouter Top 7 priority list (PRD §3.6.1). The
// static attach/status fields mirror the PRD; it is informational only and
// never drives registration (that is the config table's job). O6 (v0.5):
// verified rows carry the official kind + attach fields so the settings page
// can prefill the config form; the commands match the agenthub-connect usage
// pinned in internal/acpclient/acp_kinds.go. pi/Strix stay pending (N1): no
// official command is offered, and the third-party adapters stay out of scope.
var agentConfigRoster = []map[string]any{
	{"name": "Hermes Agent", "tokens": "2.25T", "ratio": "22.1%", "attach": "acp-connector", "status": "verified", "kind": "hermes", "attachMode": "acp-connector", "connectCommand": "agenthub-connect -agent-kind hermes -- hermes acp"},
	{"name": "pi", "tokens": "2.12T", "ratio": "42.9%", "attach": "rpc (待评估)", "status": "pending"},
	{"name": "Claude Code", "tokens": "2.0T", "ratio": "62.5%", "attach": "hook", "status": "verified", "kind": "claude_code", "attachMode": "hook", "hookEvent": "Notification / SessionEnd"},
	{"name": "Kilo Code", "tokens": "896B", "ratio": "71.3%", "attach": "acp-connector", "status": "verified", "kind": "kilo_code", "attachMode": "acp-connector", "connectCommand": "agenthub-connect -agent-kind kilo_code -- kilo acp"},
	{"name": "Strix", "tokens": "604B", "ratio": "77.3%", "attach": "MCP (待评估)", "status": "pending"},
	{"name": "DeepSeek Harness", "tokens": "459B", "ratio": "81.8%", "attach": "acp-connector", "status": "verified", "kind": "deepseek_harness", "attachMode": "acp-connector", "connectCommand": "agenthub-connect -agent-kind deepseek_harness -- dsh acp"},
	// Codex status events are unconfirmed (PRD 附录/D5): hook approval intake
	// only, so no hookEvent is offered for prefill.
	{"name": "Codex", "tokens": "411B", "ratio": "85.8%", "attach": "hook", "status": "verified", "kind": "codex", "attachMode": "hook"},
}

// handleListAgentConfigs serves both the registered config rows and the static
// priority roster (PRD §3.5.2 / §3.6.1). O1 (v0.5): every config row gains a
// `connected` flag read from the live bridge registry, so "登记" and "接入"
// are honestly distinct states in the UI.
func (s *Server) handleListAgentConfigs(w http.ResponseWriter, r *http.Request) {
	configs, err := s.store.ListAgentConfigs(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if configs == nil {
		configs = []*acpclient.AgentConfig{}
	}
	connected := map[string]bool{}
	for _, c := range configs {
		if s.bridge.KindConnected(c.Kind) {
			connected[c.Kind] = true
		}
	}
	views := make([]map[string]any, 0, len(configs))
	for _, c := range configs {
		raw, err := json.Marshal(c)
		if err != nil {
			continue
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			continue
		}
		m["connected"] = connected[c.Kind]
		views = append(views, m)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"configs": views,
		"roster":  agentConfigRoster,
	})
}

// handleCreateAgentConfig validates and stores one config. Duplicate kind or
// invalid attachMode returns a structured code the UI can render verbatim.
func (s *Server) handleCreateAgentConfig(w http.ResponseWriter, r *http.Request) {
	var body acpclient.AgentConfig
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	body.Kind = strings.TrimSpace(body.Kind)
	if body.Kind == "" {
		writeErrorC(w, http.StatusBadRequest, "kind_required", "kind 不能为空")
		return
	}
	if body.AttachMode != "acp-connector" && body.AttachMode != "hook" {
		writeErrorC(w, http.StatusBadRequest, "attach_mode_invalid", "attachMode 必须是 acp-connector 或 hook")
		return
	}
	if s.store.EnsureAgentConfigExists(r.Context(), body.Kind) {
		writeErrorC(w, http.StatusConflict, "kind_exists", "该 Agent 已接入")
		return
	}
	now := time.Now().Unix()
	body.CreatedAt, body.UpdatedAt = now, now
	if body.DisplayName == "" {
		body.DisplayName = body.Kind
	}
	// Connectors whose command cannot be verified yet are saved but flagged
	// unverified (Gate1 D2); hook-only configs cannot produce all three events.
	if body.Status == "" {
		body.Status = "verified"
	}
	if body.AttachMode == "hook" {
		body.Status = "unverified"
	}
	if err := s.store.UpsertAgentConfig(r.Context(), &body); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.broadcastChange("agent-configs.changed", body.Kind)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": body})
}

// handleUpdateAgentConfig toggles enabled (and optional display fields) for
// one config. Only fields present in the JSON body are applied.
func (s *Server) handleUpdateAgentConfig(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	old, err := s.store.GetAgentConfig(r.Context(), kind)
	if err != nil {
		writeError(w, http.StatusNotFound, "unknown agent config "+kind)
		return
	}
	var patch struct {
		DisplayName    *string `json:"displayName"`
		Enabled        *bool   `json:"enabled"`
		ConnectCommand *string `json:"connectCommand"`
		HookEvent      *string `json:"hookEvent"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&patch); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	if patch.DisplayName != nil {
		old.DisplayName = *patch.DisplayName
	}
	if patch.Enabled != nil {
		old.Enabled = *patch.Enabled
	}
	if patch.ConnectCommand != nil {
		old.ConnectCommand = *patch.ConnectCommand
	}
	if patch.HookEvent != nil {
		old.HookEvent = *patch.HookEvent
	}
	old.UpdatedAt = time.Now().Unix()
	if err := s.store.UpsertAgentConfig(r.Context(), old); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.broadcastChange("agent-configs.changed", kind)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "config": old})
}

// handleDeleteAgentConfig removes one config. Registered adapters for a
// deleted kind are not unregistered here (Bridge has no Remove); new events
// simply stop being persisted as configs. Existing in-flight events continue.
func (s *Server) handleDeleteAgentConfig(w http.ResponseWriter, r *http.Request) {
	kind := r.PathValue("kind")
	ok, err := s.store.DeleteAgentConfig(r.Context(), kind)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		if r.Header.Get(idempotencyHeader) != "" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alreadyDeleted": true})
			return
		}
		writeError(w, http.StatusNotFound, "unknown agent config "+kind)
		return
	}
	s.broadcastChange("agent-configs.changed", kind)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleRules exposes the policy rule table (PRD F3 / EVENT_MODEL v0.2
// §3.1): rules created by allow_session / allow_always verdicts.
func (s *Server) handleRules(w http.ResponseWriter, r *http.Request) {
	list, err := s.store.ListRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"rules": ruleViews(list, r.URL.Query())})
}

// handleDeleteRule revokes one policy rule (规则 view 删除).
func (s *Server) handleDeleteRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	old, _ := s.store.GetRule(r.Context(), id) // may be nil for an unknown id
	ok, err := s.store.RemoveRule(r.Context(), id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if !ok {
		// A retried DELETE after a daemon restart reaches a fresh idempotency
		// cache, so the row is already gone. Treat a keyed replay as success;
		// an unkeyed unknown id stays a 404 (client typo is still surfaced).
		if r.Header.Get(idempotencyHeader) != "" {
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "alreadyDeleted": true})
			return
		}
		writeError(w, http.StatusNotFound, "unknown rule "+id)
		return
	}
	s.broadcastChange("rules.changed", id)
	if old != nil && old.Scope == "always" {
		s.broadcastChange("approval-memory.changed", id)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleRestoreRule re-creates a previously deleted rule (PRD P1-8: 删除可
// 撤销). The console sends back the ruleView it captured before the DELETE;
// scope may arrive as the raw value or the "<effect> · <scope>" display
// label, so both are accepted. An id that already exists is a 409.
func (s *Server) handleRestoreRule(w http.ResponseWriter, r *http.Request) {
	var in ruleView
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeErrorC(w, http.StatusBadRequest, "invalid_body", "invalid body: "+err.Error())
		return
	}
	if in.ID == "" || in.Tool == "" || in.Effect == "" {
		writeErrorC(w, http.StatusBadRequest, "invalid_rule", "id, tool and effect are required")
		return
	}
	scope := in.Scope
	if prefix := in.Effect + " · "; strings.HasPrefix(scope, prefix) {
		scope = strings.TrimPrefix(scope, prefix)
	}
	if scope != "session" && scope != "always" {
		writeError(w, http.StatusBadRequest, "scope must be session or always")
		return
	}
	now := time.Now()
	rule := rules.Rule{
		ID:          in.ID,
		AgentKind:   in.AgentKind,
		Tool:        in.Tool,
		ArgPattern:  in.ArgPattern,
		Scope:       scope,
		Effect:      in.Effect,
		SessionID:   in.SessionID,
		CreatedFrom: in.CreatedFrom,
		CreatedAt:   now,
	}
	if err := s.store.AddRule(r.Context(), rule); err != nil {
		writeErrorC(w, http.StatusConflict, "rule_exists", "restore failed (id may already exist): "+err.Error())
		return
	}
	s.broadcastChange("rules.changed", rule.ID)
	if scope == "always" {
		s.broadcastChange("approval-memory.changed", rule.ID)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "restored": rule.ID})
}

// truncateTitle clips a prompt into a session title (UTF-8 safe enough for
// v1: cut on byte boundary then drop a partial trailing rune).
func truncateTitle(s string, n int) string {
	if len(s) <= n {
		return s
	}
	cut := s[:n]
	for i := 0; i < 3 && len(cut) > 0; i++ {
		if r := []byte(cut)[len(cut)-1]; r&0xC0 != 0x80 {
			break
		}
		cut = cut[:len(cut)-1]
	}
	return cut + "…"
}

// mustJSON marshals v, returning null on failure (never used with
// unmarshalable values).
func mustJSON(v any) json.RawMessage {
	raw, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage("null")
	}
	return raw
}

// handleNotifyStatus reports the notification channels (settings view).
func (s *Server) handleNotifyStatus(w http.ResponseWriter, r *http.Request) {
	tail := ""
	if s.notifier != nil {
		tail = s.notifier.WebhookTail()
	}
	wecomTail := ""
	if s.wecom != nil {
		wecomTail = s.wecom.WebhookTail()
	}
	// Honest flags (vibe-trial B6): desktop mirrors web-push availability,
	// task_completion mirrors whether an IM webhook can actually receive
	// the task events; browser-granted switches stay client-side.
	writeJSON(w, http.StatusOK, map[string]any{
		"desktop":          s.push != nil,
		"feishu":           s.notifier != nil,
		"feishu_tail":      tail,
		"wecom":            s.wecom != nil,
		"wecom_tail":       wecomTail,
		"task_completion":  s.notifier != nil || s.wecom != nil,
		"retention_days":   s.retentionDays,
		"version":          Version,
		"push":             s.push != nil,
		"push_subscribers": s.pushCount(),
		"vapid_public_key": s.vapidPublicKey(),
	})
}

// handleNotifyTest sends a test message over the configured notifier
// (WeCom takes precedence when set; otherwise Feishu).
func (s *Server) handleNotifyTest(w http.ResponseWriter, r *http.Request) {
	// Honor the requested channel when both are configured (vibe-trial S2:
	// the channel param used to be ignored and errors leaked the webhook
	// URL, which carries the signed secret).
	channel := strings.TrimSpace(r.URL.Query().Get("channel"))
	if channel == "" {
		channel = channelFromBody(r)
	}
	if channel == "wecom" && s.wecom == nil {
		writeError(w, http.StatusNotImplemented, "企微机器人未配置（-wecom-webhook / -wecom-aibot-*）")
		return
	}
	if channel == "feishu" && s.notifier == nil {
		writeError(w, http.StatusNotImplemented, "飞书 webhook 未配置（-feishu-webhook）")
		return
	}
	if channel == "" && s.wecom != nil {
		channel = "wecom"
	}
	if channel == "" {
		if s.notifier == nil {
			writeError(w, http.StatusNotImplemented, "no webhook notifier configured")
			return
		}
		channel = "feishu"
	}
	var err error
	if channel == "wecom" {
		err = s.wecom.Test(r.Context())
	} else {
		err = s.notifier.Test(r.Context())
	}
	if err != nil {
		writeError(w, http.StatusBadGateway, sanitizeNotifyErr(err.Error()))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "channel": channel})
}

// channelFromBody pulls {"channel": "..."} out of the request body when the
// query string did not carry one.
func channelFromBody(r *http.Request) string {
	var body struct {
		Channel string `json:"channel"`
	}
	if r.Body != nil {
		_ = json.NewDecoder(io.LimitReader(r.Body, 4*1024)).Decode(&body)
	}
	return strings.TrimSpace(body.Channel)
}

// sanitizeNotifyErr strips URLs (webhook URLs embed the signing secret) and
// caps the length before echoing a notifier error to the console.
func sanitizeNotifyErr(msg string) string {
	if i := strings.Index(msg, "http"); i >= 0 {
		msg = msg[:i] + "<url 已隐藏>"
	}
	msg = strings.TrimSpace(msg)
	if len(msg) > 200 {
		msg = msg[:200] + "…"
	}
	return msg
}

// handleSessionFork creates a Hub-side fork of a session (PRD F7/D14:
// fork is the explicit secondary action; D15: agent-context resume for
// CC/Codex CLI arrives with the M2 native-resume work — the fork records
// lineage and lets the operator continue in a fresh session).
func (s *Server) handleSessionFork(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	fork := &acpclient.Session{
		ID:        fmt.Sprintf("%s-fork-%s", id, shortHex()),
		AgentKind: sess.AgentKind,
		CWD:       sess.CWD,
		Model:     sess.Model,
		Provider:  sess.Provider,
		// Ghost hygiene (vibe-trial B8): a fork has no agent behind it, so it
		// must not advertise origin=managed/active like a live dispatch —
		// that used to make it indistinguishable and even continuable.
		Status:          acpclient.StatusAwaitingInput,
		Origin:          "fork",
		ParentSessionID: sess.ID,
		Title:           "fork: " + sess.Title,
	}
	if err := s.store.CreateSession(r.Context(), fork); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.bridge.RecordFork(sess, fork)
	writeJSON(w, http.StatusOK, map[string]any{"sessionId": fork.ID, "parentSessionId": fork.ParentSessionID})
}

// nativeResumeCommand builds the system-terminal resume command for agent
// kinds with native interactive resume (EVENT_MODEL §6 table); ACP-only
// kinds have none, so the terminal button hides for them (PRD F8).
// terminalUnavailable explains why the terminal button cannot work for a
// given session (vibe-trial S17/D8: the old path handed out
// `codex resume task-*` — the Hub's synthetic id, which no real agent
// knows — so the command failed the moment it was pasted).
func terminalUnavailable(sess *acpclient.Session) (string, bool) {
	if sess.Origin == "managed" && strings.HasPrefix(sess.ID, "task-") && sess.AgentSessionID == "" {
		return "托管任务的会话 ID 由 Hub 合成，agent 不认识它，无法直接 resume；请使用「继续此会话」（重新派发）或在系统终端以 agent 自己的会话 ID 恢复", true
	}
	return "", false
}

func nativeResumeCommand(kind, sessionID string) (string, bool) {
	switch kind {
	case acpclient.AgentKindClaudeCode:
		return fmt.Sprintf("claude --resume %s", sessionID), true
	case acpclient.AgentKindCodex:
		return fmt.Sprintf("codex resume %s", sessionID), true
	default:
		return "", false
	}
}

// handleSessionTerminal opens the OS terminal in the session cwd resuming the
// session (PRD F8/D15: 一键拉起系统终端).
func (s *Server) handleSessionTerminal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	if why, bad := terminalUnavailable(sess); bad {
		writeErrorC(w, http.StatusConflict, "terminal_unavailable", why)
		return
	}
	// R8: native resume targets the agent's own session id (agentSessionId,
	// captured from session/new); fall back to the Hub's task-* id only when
	// the agent never reported one (legacy runs).
	resumeID := sess.AgentSessionID
	if resumeID == "" {
		resumeID = sess.ID
	}
	cmd, ok := nativeResumeCommand(sess.AgentKind, resumeID)
	if !ok {
		writeError(w, http.StatusConflict, "该 Agent 类型无原生交互式恢复命令，请在 Hub 内查看（PRD F8）")
		return
	}
	if err := s.platform.OpenSessionTerminal(r.Context(), platform.TerminalRequest{CWD: sess.CWD, Command: cmd}); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "command": cmd, "cwd": sess.CWD})
}

// handleSessionTerminalWS is the browser-embedded terminal endpoint (PRD: xterm.js +
// ConPTY + WebSocket). It opens a ConPTY session running the agent's native resume
// command in the session cwd and bridges PTY <-> WebSocket bidirectionally.
// It reuses the same session/auth model as the rest of the console.
func (s *Server) handleSessionTerminalWS(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	// P1-6: upgrade FIRST, then speak a structured protocol. Failures that
	// used to pre-empt the handshake (409/500 → browser saw 1006 with no
	// reason) now arrive as a {type:"error",reason} frame the UI can show
	// next to a 重试 button.
	upgrader := websocket.Upgrader{
		ReadBufferSize:  4 * 1024,
		WriteBufferSize: 4 * 1024,
		CheckOrigin: func(r *http.Request) bool {
			// vibe-trial C2: the old check compared r.Host (the SERVER's own
			// host) against hardcoded :8799 constants — every Origin passed
			// on the default port, and every legit request failed on any
			// other port (terminal-ws 401 on :18899). Same-origin policy
			// now lives in one place: sameOriginOK.
			return sameOriginOK(r)
		},
	}
	conn, err := upgrader.Upgrade(w, r, nil)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	defer conn.Close()
	sendFrame := func(kind, reason string) {
		_ = conn.WriteMessage(websocket.TextMessage, []byte(`{"type":"`+kind+`","reason":`+strconv.Quote(reason)+`}`))
	}
	if why, bad := terminalUnavailable(sess); bad {
		sendFrame("error", why)
		return
	}
	// R8: native resume targets the agent's own session id.
	resumeID := sess.AgentSessionID
	if resumeID == "" {
		resumeID = sess.ID
	}
	cmd, ok := nativeResumeCommand(sess.AgentKind, resumeID)
	if !ok {
		sendFrame("error", "该 Agent 类型无内嵌交互式终端，请使用系统终端（PRD F8）")
		return
	}
	// conpty.Start needs a real executable; claude/codex live as *.ps1 wrappers
	// in the npm bin dir, so run via powershell on Windows.
	ptyCmd := `powershell.exe -NoProfile -Command "` + cmd + `"`
	ptySess, err := pty.NewSession(r.Context(), ptyCmd, 120, 30)
	if err != nil {
		sendFrame("error", "终端进程启动失败: "+err.Error())
		return
	}
	sendFrame("ready", "")
	s.ptyMu.Lock()
	s.ptySessions[id] = ptySess
	s.ptyMu.Unlock()
	defer func() {
		s.ptyMu.Lock()
		delete(s.ptySessions, id)
		s.ptyMu.Unlock()
		_ = ptySess.Close()
	}()

	writeToWS := func(b []byte) error {
		return conn.WriteMessage(websocket.BinaryMessage, b)
	}
	readFromWS := func() ([]byte, error) {
		_, msg, err := conn.ReadMessage()
		return msg, err
	}

	ctx := r.Context()
	if err := pty.Pump(ctx, ptySess, writeToWS, readFromWS); err != nil && err != context.Canceled {
		s.log.Printf("pty pump ended for session %s: %v", id, err)
	}
}
func (s *Server) pushCount() int {
	if s.push == nil {
		return 0
	}
	return s.push.Count()
}

// vapidPublicKey exposes the VAPID public key for browser subscriptions.
func (s *Server) vapidPublicKey() string {
	if s.push == nil {
		return ""
	}
	return s.push.PublicKey()
}

// shortHex generates a short random suffix for fork ids.
func shortHex() string {
	buf := make([]byte, 3)
	if _, err := rand.Read(buf); err != nil {
		return strconv.FormatInt(time.Now().UnixNano()%0xffffff, 16)
	}
	return hex.EncodeToString(buf)
}

// handlePushSubscribe registers a browser push subscription (PRD F9/M1.5).
func (s *Server) handlePushSubscribe(w http.ResponseWriter, r *http.Request) {
	if s.push == nil {
		writeError(w, http.StatusNotImplemented, "web push not configured")
		return
	}
	var sub push.Subscription
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&sub); err != nil {
		writeError(w, http.StatusBadRequest, "invalid subscription: "+err.Error())
		return
	}
	if sub.Endpoint == "" {
		writeError(w, http.StatusBadRequest, "endpoint is required")
		return
	}
	s.push.Subscribe(sub)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleFavicon serves the same mark as the inline data-URI in index.html, so
// WebViews that still probe /favicon.ico do not produce a 404.
func (s *Server) handleFavicon(w http.ResponseWriter, r *http.Request) {
	svg := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" rx="7" fill="#e0a458"/><text x="16" y="23" font-size="21" font-family="sans-serif" font-weight="700" text-anchor="middle" fill="#1c1714">A</text></svg>`
	w.Header().Set("Content-Type", "image/svg+xml")
	w.Header().Set("Cache-Control", "public, max-age=86400")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, svg)
}

// handleVendor serves the small, fixed allowlist of locally vendored terminal
// assets. A literal allowlist (not a joined path) keeps path traversal out.
func (s *Server) handleVendor(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var contentType string
	switch name {
	case "xterm.js", "addon-fit.js":
		contentType = "text/javascript; charset=utf-8"
	case "xterm.css":
		contentType = "text/css; charset=utf-8"
	default:
		http.NotFound(w, r)
		return
	}
	raw, err := fs.ReadFile(webFS, "web/vendor/"+name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("Cache-Control", "public, max-age=3600")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// handleSW serves the Service Worker (same-origin requirement for push).
func (s *Server) handleSW(w http.ResponseWriter, r *http.Request) {
	raw, err := fs.ReadFile(webFS, "web/sw.js")
	if err != nil {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
	w.Header().Set("Service-Worker-Allowed", "/")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

// #1: the console is split into index.html + console.css + console.js. The two
// assets are served separately with an ETag so an upgrade revalidates instead
// of running stale JS against a new daemon. #7 adds the generated OpenAPI doc.
var webAssetTypes = map[string]string{
	"console.css": "text/css; charset=utf-8",
	"console.js":  "text/javascript; charset=utf-8",
	"openapi.json": "application/json; charset=utf-8",
}

// readWebFile reads one console source: the on-disk file in dev mode (hot
// update, never cached), the embedded copy otherwise (revalidated by ETag).
func (s *Server) readWebFile(name string) (raw []byte, cacheControl string, err error) {
	if s.devMode {
		if dir := s.devConsoleDir(); dir != "" {
			if b, e := os.ReadFile(filepath.Join(dir, name)); e == nil {
				return b, "no-store", nil
			}
		}
	}
	b, e := fs.ReadFile(webFS, "web/"+name)
	return b, "no-cache", e
}

// devConsoleDir locates the console sources in a dev checkout. The documented
// dev workflow runs the daemon from the repo root; tests point devWebDir at a
// temp dir instead.
func (s *Server) devConsoleDir() string {
	if s.devWebDir != "" {
		return s.devWebDir
	}
	dir := filepath.Join("internal", "server", "web")
	if _, err := os.Stat(filepath.Join(dir, "console.js")); err == nil {
		return dir
	}
	return ""
}

// SetDevWebDir overrides the dev-mode console source directory.
func (s *Server) SetDevWebDir(dir string) { s.devWebDir = dir }

// handleWebAsset serves one of the split console/API assets.
func (s *Server) handleWebAsset(name string) http.HandlerFunc {
	contentType := webAssetTypes[name]
	return func(w http.ResponseWriter, r *http.Request) {
		raw, cacheControl, err := s.readWebFile(name)
		if err != nil {
			http.NotFound(w, r)
			return
		}
		sum := sha256.Sum256(raw)
		etag := `"` + hex.EncodeToString(sum[:8]) + `"`
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Cache-Control", cacheControl)
		w.Header().Set("ETag", etag)
		if inm := r.Header.Get("If-None-Match"); inm != "" && strings.Contains(inm, etag) {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(raw)
	}
}

// handleDevAssets reports a hash of the console sources so the open page can
// reload itself after an edit (#1 hot update). Dev mode only.
func (s *Server) handleDevAssets(w http.ResponseWriter, r *http.Request) {
	if !s.devMode {
		http.NotFound(w, r)
		return
	}
	h := sha256.New()
	for _, name := range []string{"index.html", "console.css", "console.js"} {
		raw, _, err := s.readWebFile(name)
		if err != nil {
			continue
		}
		_, _ = h.Write([]byte(name))
		_, _ = h.Write(raw)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"dev":  true,
		"hash": hex.EncodeToString(h.Sum(nil))[:16],
	})
}

// handleSessionContinue is PRD F7's "继续此会话". Three session flavours need
// different transport:
//
//   - F6 task-queue sessions (origin=managed, id "task-*"): the driving CLI was
//     a one-shot headless run that already exited, so no connector owns the
//     session id. Re-dispatch a fresh task in the same cwd / agent kind, which
//     reuses the work context and shows up in the task ledger.
//   - Connector-hosted managed ACP sessions (origin=managed, other ids): ride
//     the Hub→agent command bus, with prompt as ACP content blocks.
//   - Attached claude_code / codex sessions: resume through the vendor's
//     native headless command (internal/runner).
func (s *Server) handleSessionContinue(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Text   string `json:"text"`
		Prompt string `json:"prompt"` // accepted alias (vibe-trial S4)
	}
	// Session existence first (vibe-trial S4: an unknown session used to
	// report the confusing "text is required").
	sess, err := s.store.GetSession(r.Context(), id)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid body: "+err.Error())
		return
	}
	text := strings.TrimSpace(body.Text)
	if text == "" {
		text = strings.TrimSpace(body.Prompt)
	}
	if text == "" {
		writeError(w, http.StatusBadRequest, "text is required")
		return
	}
	// A fork has no agent behind it — continuing one used to redispatch a
	// task with a ghost parent (vibe-trial B8).
	if sess.Origin == "fork" {
		writeErrorC(w, http.StatusConflict, "fork_not_continuable", "分叉副本没有接入的 agent，无法继续；请对父会话继续或直接派发新任务")
		return
	}
	if sess.Origin == acpclient.OriginManaged {
		// F6 tasks are one-shot CLI invocations. Broadcasting session/prompt
		// for their synthetic id reaches unrelated connectors, which reject the
		// unknown session (and a bare-string prompt) and mark the turn failed.
		// Re-dispatching in the same workspace is the honest "reuse" semantic.
		if strings.HasPrefix(id, "task-") {
			if s.tasks == nil {
				writeError(w, http.StatusConflict, "任务队列不可用，无法重新派发该会话")
				return
			}
			// Session control C-4: when the agent's REAL session id is known
			// (recorded by the ACP pump), a continue is a RESUME TURN on the
			// same session row — the pump sends `session/resume` so the agent
			// continues the same conversation, and events keep flowing into
			// this session (turns/answer accumulate).
			if sess.AgentSessionID != "" &&
				(sess.AgentKind == acpclient.AgentKindClaudeCode || sess.AgentKind == acpclient.AgentKindCodex) {
				t, err := s.tasks.EnqueueInSession(r.Context(), sess.AgentKind, sess.CWD, text, id)
				if err != nil {
					writeError(w, http.StatusConflict, err.Error())
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{
					"ok": true, "mode": "session-resume", "task_id": t.ID,
					"session_id":       id,
					"agent_session_id": sess.AgentSessionID,
				})
				return
			}
			// Create the child session row FIRST so the lineage is durable
			// regardless of scheduling (vibe-trial A10: writing it after
			// Enqueue raced the queue's async tryStart and silently lost).
			// tryStart's existing-session branch reuses this row.
			childID := "task-" + shortHex()
			child := &acpclient.Session{
				ID:              childID,
				AgentKind:       sess.AgentKind,
				CWD:             sess.CWD,
				Status:          acpclient.StatusActive,
				Origin:          acpclient.OriginManaged,
				ParentSessionID: id,
				Title:           truncateTitle(text, 80),
			}
			if err := s.store.CreateSession(r.Context(), child); err != nil {
				writeError(w, http.StatusInternalServerError, err.Error())
				return
			}
			t, err := s.tasks.EnqueueInSession(r.Context(), sess.AgentKind, sess.CWD, text, childID)
			if err != nil {
				writeError(w, http.StatusConflict, err.Error())
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{
				"ok": true, "mode": "task-redispatch", "task_id": t.ID,
				"session_id":        childID,
				"parent_session_id": id,
			})
			return
		}
		// Connector-hosted managed ACP: forward over the command bus. ACP
		// session/prompt takes content blocks, not a bare string; the connector
		// flattens them into text for Hub bookkeeping and forwards the original
		// params to the agent verbatim.
		sent, err := s.bridge.SendAgentRequest(AgentRequest{
			AgentKind: sess.AgentKind,
			Method:    "session/prompt",
			Params: mustJSON(map[string]any{
				"sessionId": id,
				"prompt":    []any{map[string]any{"type": "text", "text": text}},
			}),
		})
		if err != nil {
			writeError(w, http.StatusConflict, err.Error())
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session_id": id, "mode": "managed", "requestId": sent.RequestID})
		return
	}
	if s.runner == nil || !runner.SupportsResume(sess.AgentKind) {
		writeError(w, http.StatusConflict, "该会话不支持原生续跑（仅 attached 的 claude_code/codex）")
		return
	}
	newID, started, err := s.runner.Continue(r.Context(), sess.AgentKind, sess.ID, sess.CWD, body.Text)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	if !started {
		writeError(w, http.StatusConflict, "该会话已有续跑在进行中")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "session_id": newID, "mode": "native-resume"})
}

// handleHookIntake is the blocking call a Claude Code PreToolUse / Codex
// PermissionRequest hook makes (PRD F3). Flow: decode → route to the
// agent-kind adapter → gate (rules → memory → risk → human) → wait for the
// verdict (or time out, failing closed) → return the verdict as JSON.
func (s *Server) handleHookIntake(w http.ResponseWriter, r *http.Request) {
	raw := readHookBody(w, r)
	if raw == nil {
		return
	}
	var eventType struct {
		EventType string `json:"eventType"`
		Event     string `json:"event"`
	}
	if err := json.Unmarshal(raw, &eventType); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	kind := strings.TrimSpace(eventType.EventType)
	if kind == "" {
		kind = strings.TrimSpace(eventType.Event)
	}
	// PRD §3.3/§3.4 + design T7: status-only hooks never enter IntakeToolCall.
	if kind == "clarification" || kind == "session_end" {
		s.handleHookStatusEvent(w, r.Context(), raw, kind)
		return
	}
	var in acpclient.HookIntake
	if err := json.Unmarshal(raw, &in); err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return
	}
	// O1 pill: a hook call proves the agent process is live for this kind.
	s.bridge.TouchHookKind(in.AgentKindOr(acpclient.AgentKindClaudeCode))
	// A Claude Code hook reports its own session UUID, while the task page
	// tracks the same tool call under task-<id>. Without normalization the
	// same Write produces two approval cards and the decision delivered to
	// the hook waiter never reaches the task session's gate. Map the hook
	// intake to the most recent running task in the same cwd/agent-kind so
	// one verdict drives one approval record.
	oldSessionID := in.SessionID
	in.SessionID = s.canonicalHookSessionID(r.Context(), &in)
	if in.SessionID != oldSessionID {
		s.log.Printf("hook intake session normalized: %s -> %s", oldSessionID, in.SessionID)
	}

	a, err := s.bridge.AdapterFor(in.AgentKindOr(acpclient.AgentKindClaudeCode))
	if err != nil {
		// Unknown agent kind: fail closed so the agent never runs ungated.
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"outcome":    acpclient.OutcomeUnavailable,
			"rule_scope": acpclient.ScopeNone,
			"note":       err.Error(),
		})
		return
	}
	dec, requestID, err := a.IntakeToolCall(r.Context(), in, acpclient.IntakeTimeout)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"outcome":    acpclient.OutcomeUnavailable,
			"rule_scope": acpclient.ScopeNone,
			"note":       "intake failed: " + err.Error(),
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"request_id": requestID,
		"outcome":    dec.Outcome,
		"rule_scope": dec.RuleScope,
		"note":       dec.Note,
	})
}

// readHookBody caps the hook payload once so status events and tool-call
// intake share one decode boundary.
func readHookBody(w http.ResponseWriter, r *http.Request) []byte {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid json: "+err.Error())
		return nil
	}
	return raw
}

// handleHookStatusEvent turns a Claude Code Notification (clarification) or
// SessionEnd (session_end) hook into the same normalized events as ACP
// session/update, deduplicated by sessionId+status on the bridge.
func (s *Server) handleHookStatusEvent(w http.ResponseWriter, ctx context.Context, raw []byte, eventType string) {
	var in acpclient.HookIntake
	_ = json.Unmarshal(raw, &in)
	in.SessionID = s.canonicalHookSessionID(ctx, &in)
	agentKind := in.AgentKindOr(acpclient.AgentKindClaudeCode)
	s.bridge.TouchHookKind(agentKind) // O1 pill
	var payload struct {
		RequestID string `json:"requestId"`
		Question  string `json:"question"`
		Message   string `json:"message"`
		Status    string `json:"status"`
		Summary   string `json:"summary"`
		Reason    string `json:"reason"`
	}
	_ = json.Unmarshal(raw, &payload)
	switch eventType {
	case "clarification":
		question := payload.Question
		if question == "" {
			question = payload.Message
		}
		if question == "" {
			question = payload.Reason
		}
		s.bridge.PublishClarification(in.SessionID, agentKind, payload.RequestID, question, in.Cwd)
	case "session_end":
		status := payload.Status
		if status == "" {
			status = acpclient.StatusCompleted
		}
		summary := contentSnippet(payload.Summary, 120)
		if summary == "" {
			summary = contentSnippet(payload.Message, 120)
		}
		if summary == "" {
			summary = contentSnippet(payload.Reason, 120)
		}
		s.bridge.PublishSessionEnd(in.SessionID, status, agentKind, summary)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "eventType": eventType})
}

// canonicalHookSessionID resolves a hook-reported session UUID to the task
// session the UI displays. Claude Code's PreToolUse hook sends its own UUID,
// while AgentHub dispatches the task as session "task-<id>". Normalizing by
// cwd + agent kind keeps the hook waiter, the approval card and the task
// status on one session so a single decision resumes the agent. It falls
// back to the reported ID when no running task matches.
func (s *Server) canonicalHookSessionID(ctx context.Context, in *acpclient.HookIntake) string {
	reported := strings.TrimSpace(in.SessionID)
	if s.tasks == nil || strings.TrimSpace(in.Cwd) == "" {
		return reported
	}
	tasks, err := s.tasks.ListTasks(ctx, "running")
	if err != nil {
		return reported
	}
	wantCwd := filepath.Clean(in.Cwd)
	wantKind := in.AgentKindOr(acpclient.AgentKindClaudeCode)
	var best *acpclient.Task
	for _, task := range tasks {
		if task == nil || task.SessionID == "" {
			continue
		}
		if !strings.EqualFold(task.AgentKind, wantKind) {
			continue
		}
		if !strings.EqualFold(filepath.Clean(task.CWD), wantCwd) {
			continue
		}
		if best == nil || task.CreatedAt > best.CreatedAt {
			best = task
		}
	}
	if best != nil {
		return best.SessionID
	}
	return reported
}

// ensure embed is used through webFS in server.go (compile-time guard).
var _ = embed.FS{}
