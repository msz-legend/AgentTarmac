// Package server implements the AgentTarmac daemon: the ACP bridge that hosts
// runtime adapters (agent_kind=claude_code), the HTTP/WS API on
// 127.0.0.1:8799 and the Bearer-token auth boundary.
package server

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/buildinfo"
)

// ACPAdapter is the contract the bridge requires from a runtime adapter.
// *acpclient.BaseAdapter (via the ClaudeCode/Codex flavors) is the implementation.
type ACPAdapter interface {
	AgentKind() string
	HandleFrame(method string, params json.RawMessage) (json.RawMessage, error)
	ResolvePermission(requestUID string, dec acpclient.PermissionDecision) (acpclient.PermissionResolution, error)
	IntakeToolCall(ctx context.Context, in acpclient.HookIntake, deadline time.Duration) (acpclient.Decision, string, error)
	Initialize(ctx context.Context) error
}

// Bridge connects adapters to the daemon: it routes inbound ACP frames to the
// adapter registered for their agent kind and fans outbound frames out to
// WebSocket subscribers.
type Bridge struct {
	log *log.Logger

	store    *acpclient.Store // optional; stamps agent.kind on ring events (ENV-1)
	mu       sync.RWMutex
	adapters map[string]ACPAdapter

	subMu sync.Mutex
	subs  map[chan []byte]struct{}

	evMu     sync.Mutex
	uiEvents []UIEvent // in-memory ring backing GET /api/events (UI 稿 §11)

	// WS replay: every broadcast gets a monotonic seq and a JSON snapshot.
	// ReplaySince lets a reconnecting tab ask only for events it missed.
	replayMu sync.Mutex
	seq      uint64
	replay   []replayFrame

	// In-memory notification state (PRD §4 / design T4/T5/T7):
	// once per session+status for clarification / session_end, plus the
	// requestId→session mapping needed to route a phone answer back.
	notifMu        sync.Mutex
	notified       map[string]bool
	clarifications map[string]clarificationRef
	clarifyBySess  map[string]string
	clarifyWaiters map[string]bool

	// O1 (v0.5) liveness for the settings page 已连接/未连接 pill: WS clients
	// that announced themselves as connectors (role=connector&kind=…) are
	// counted while their socket lives; hook intake kinds get a timestamp and
	// count as connected for hookSeenTTL. Display-only best effort — never
	// used for routing or security decisions.
	connMu     sync.Mutex
	connectors map[string]int
	hookSeen   map[string]time.Time
}

// hookSeenTTL is how long a hook-reported kind stays "connected" after its
// last intake event. Hooks fire per agent event, so an idle agent decays to
// 未连接 — honest, since nothing proves the hook process is alive between calls.
const hookSeenTTL = 15 * time.Minute

// ConnectorConnected records one live connector socket for a kind.
func (b *Bridge) ConnectorConnected(kind string) {
	if kind == "" {
		return
	}
	b.connMu.Lock()
	defer b.connMu.Unlock()
	if b.connectors == nil {
		b.connectors = map[string]int{}
	}
	b.connectors[kind]++
}

// ConnectorDisconnected removes one live connector socket for a kind.
func (b *Bridge) ConnectorDisconnected(kind string) {
	if kind == "" {
		return
	}
	b.connMu.Lock()
	defer b.connMu.Unlock()
	if n := b.connectors[kind]; n <= 1 {
		delete(b.connectors, kind)
	} else {
		b.connectors[kind] = n - 1
	}
}

// TouchHookKind stamps a hook intake for a kind (O1 pill).
func (b *Bridge) TouchHookKind(kind string) {
	if kind == "" {
		return
	}
	b.connMu.Lock()
	defer b.connMu.Unlock()
	if b.hookSeen == nil {
		b.hookSeen = map[string]time.Time{}
	}
	b.hookSeen[kind] = time.Now()
}

// KindConnected reports whether a kind has a live connector or a recent hook.
func (b *Bridge) KindConnected(kind string) bool {
	b.connMu.Lock()
	defer b.connMu.Unlock()
	if b.connectors[kind] > 0 {
		return true
	}
	last, ok := b.hookSeen[kind]
	return ok && time.Since(last) <= hookSeenTTL
}

// replayFrame is one raw WS frame buffered for reconnect replay.
type replayFrame struct {
	seq uint64
	raw []byte
}

// clarificationRef is the in-memory association for a clarification_request
// id. It is intentionally daemon-lifetime only (PRD §4.3: after a restart
// the original process may be gone, so an answer is recorded but not delivered).
type clarificationRef struct {
	sessionID string
	agentKind string
}

// Version is the daemon version surfaced in the console (settings + statusline).
// It comes from internal/buildinfo so a release build reports its git tag and a
// local build honestly says "dev" (vibe-opt #2).
var Version = buildinfo.Version

// UIEvent is the web-console event shape — the PRD §6 / EVENT_MODEL v0.2
// frozen envelope: v=2, event_id, RFC3339(ms) UTC timestamp, agent ref,
// session_id, type, risk, typed payload. Served by GET /api/events and
// mirrored live over the WS feed.
type UIEvent struct {
	V         int            `json:"v"` // 2 per EVENT_MODEL v0.2 (C1)
	EventID   string         `json:"event_id"`
	TS        string         `json:"ts"` // RFC3339, UTC, ms precision
	Agent     *UIEventAgent  `json:"agent,omitempty"`
	SessionID string         `json:"session_id,omitempty"`
	Type      string         `json:"type"`
	Risk      string         `json:"risk,omitempty"` // tool_call / permission_request 必填
	Payload   map[string]any `json:"payload,omitempty"`
}

// UIEventAgent attributes an event to an agent kind.
type UIEventAgent struct {
	Kind       string `json:"kind,omitempty"`
	Version    string `json:"version,omitempty"`
	InstanceID string `json:"instance_id,omitempty"`
}

// instanceID is the daemon's real instance identity (the stable hubID from
// <data>/identity.json), shown next to every agent attribution in the console.
// It stays "hub" only when no pairing store is configured (unit tests).
var instanceID = "hub"

// SetInstanceID records the real identity. Called once from SetPairingStore.
func SetInstanceID(id string) {
	if id != "" {
		instanceID = id
	}
}

// InstanceID returns the current instance identity.
func InstanceID() string { return instanceID }

// agentRef stamps the agent attribution block; nil when the kind is unknown
// (the envelope then falls back to the session lookup in recordUIEvent).
func agentRef(kind string) *UIEventAgent {
	if kind == "" {
		return nil
	}
	return &UIEventAgent{Kind: kind, Version: Version, InstanceID: InstanceID()}
}

// uiEventRingCap bounds the in-memory event ring backing GET /api/events
// (spec §11: the console replays the feed on load). Events are daemon-lifetime
// only; the durable audit lives in SQLite (approval_history / tool_calls).
const uiEventRingCap = 500

// wsReplayCap bounds the WS replay window. Events older than this can still be
// read from /api/events; the WS path only closes a short reconnect gap.
const wsReplayCap = 500

// newEventID generates a uuid-shaped event id (v7 ordering is not required
// here; the ring preserves order).
func newEventID() string {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "evt_" + fmt.Sprintf("%d", time.Now().UnixNano())
	}
	// RFC 4122-ish formatting for readability.
	buf[6] = (buf[6] & 0x0f) | 0x70
	buf[8] = (buf[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", buf[0:4], buf[4:6], buf[6:8], buf[8:10], buf[10:16])
}

// SetStore attaches the persistence layer so ring events can be attributed
// to their agent kind (EVENT_MODEL v0.2: every envelope carries agent).
func (b *Bridge) SetStore(store *acpclient.Store) { b.store = store }

// agentKindFor looks up the owning agent kind for a session (best effort,
// never blocks the ring).

// kindForRequest resolves the adapter kind that owns a pending request via
// the persisted permission_request row → its session → agent_kind. Falls
// back to claude_code when the row or session is unknown (legacy behaviour).
func (b *Bridge) kindForRequest(requestUID string) string {
	if b.store == nil {
		return acpclient.AgentKindClaudeCode
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	pr, err := b.store.GetPermissionRequestByUID(ctx, requestUID)
	if err != nil || pr.SessionID == "" {
		return acpclient.AgentKindClaudeCode
	}
	sess, err := b.store.GetSession(ctx, pr.SessionID)
	if err != nil || sess.AgentKind == "" {
		return acpclient.AgentKindClaudeCode
	}
	return sess.AgentKind
}

// agentKindFor looks up the owning agent kind for a session (best effort,
// never blocks the ring).
func (b *Bridge) agentKindFor(sessionID string) string {
	if b.store == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	sess, err := b.store.GetSession(ctx, sessionID)
	if err != nil {
		return ""
	}
	return sess.AgentKind
}

// recordUIEvent stamps the frozen envelope fields and appends to the ring
// (never blocks, never fails).
func (b *Bridge) recordUIEvent(e UIEvent) UIEvent {
	e.V = 2
	if e.EventID == "" {
		e.EventID = newEventID()
	}
	if e.TS == "" {
		e.TS = time.Now().UTC().Format("2006-01-02T15:04:05.000Z07:00")
	}
	if e.Agent == nil && e.SessionID != "" {
		if kind := b.agentKindFor(e.SessionID); kind != "" {
			e.Agent = &UIEventAgent{Kind: kind}
		}
	}
	b.evMu.Lock()
	b.uiEvents = append(b.uiEvents, e)
	if len(b.uiEvents) > uiEventRingCap {
		b.uiEvents = b.uiEvents[len(b.uiEvents)-uiEventRingCap:]
	}
	b.evMu.Unlock()

	// Persist (vibe-trial B5: the ring used to evaporate on restart,
	// severing the event stream from the session archive).
	if b.store != nil {
		raw, err := json.Marshal(map[string]any{"payload": e.Payload})
		if err == nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = b.store.InsertUIEvent(ctx, &acpclient.UIEventRecord{
				Type:      e.Type,
				AgentKind: agentKindOf(e.Agent),
				SessionID: e.SessionID,
				Payload:   raw,
			})
			cancel()
		}
	}
	return e
}

// agentKindOf flattens the event agent block for persistence.
func agentKindOf(a *UIEventAgent) string {
	if a == nil {
		return ""
	}
	return a.Kind
}

// UIEvents returns a copy of the event ring, oldest first.
func (b *Bridge) UIEvents() []UIEvent {
	b.evMu.Lock()
	defer b.evMu.Unlock()
	out := make([]UIEvent, len(b.uiEvents))
	copy(out, b.uiEvents)
	return out
}

// recordFrameIn derives spec events from a successfully processed inbound
// frame. Only tool_result is recorded here: tool calls surface through their
// frame.out outcome (approved / rejected / permission_request), and status
// transitions surface through the adapter's own session/update emit — both of
// which land in RecordFrameOut. Recording them here as well would duplicate.
func (b *Bridge) recordFrameIn(f InboundFrame) {
	if f.Method != "tool_result" {
		return
	}
	var p struct {
		SessionID  string `json:"sessionId"`
		ToolCallID string `json:"toolCallId"`
		Name       string `json:"name"`
	}
	if len(f.Params) > 0 {
		if err := json.Unmarshal(f.Params, &p); err != nil {
			return
		}
	}
	b.recordUIEvent(UIEvent{Type: "tool_result",
		Agent:     &UIEventAgent{Kind: f.AgentKind, Version: Version, InstanceID: InstanceID()},
		SessionID: p.SessionID,
		Payload:   map[string]any{"tool": p.Name, "call_id": p.ToolCallID}})
}

// mapUIState maps adapter session statuses onto the spec's 7-state machine
// (UI 稿 §1.4).
func mapUIState(status string, isComplete bool) string {
	if isComplete {
		return "finished"
	}
	switch status {
	case "running":
		return "running"
	case "awaiting_approval":
		return "waiting_approval"
	case "completed": // vibe-trial B14: used to fall through to idle
		return "finished"
	case "failed":
		return "failed"
	case "closed":
		return "finished"
	default: // active, awaiting_input, ""
		return "idle"
	}
}

// RecordFrameOut derives spec events from adapter-emitted outbound frames
// (permission requests, gate outcomes, status updates). agentKind may be
// empty; the console attributes via the session row.
func (b *Bridge) RecordFrameOut(method string, params json.RawMessage) {
	var p struct {
		SessionID      string `json:"sessionId"`
		RequestID      string `json:"requestId"`
		ToolCallID     string `json:"toolCallId"`
		Name           string `json:"name"`
		Risk           string `json:"risk"`
		CommandPattern string `json:"commandPattern"`
		MainArg        string `json:"mainArg"`
		Reason         string `json:"reason"`
		Status         string `json:"status"`
		IsComplete     bool   `json:"isComplete"`
		Content        string `json:"content"`
		Plan           string `json:"plan"`
		Options        []struct {
			OptionID string `json:"optionId"`
			Name     string `json:"name"`
			Kind     string `json:"kind"`
		} `json:"options"`
	}
	if len(params) > 0 {
		if err := json.Unmarshal(params, &p); err != nil {
			return
		}
	}
	switch method {
	case "session/request_permission":
		cmd := p.MainArg
		if cmd == "" {
			cmd = p.CommandPattern
		}
		payload := map[string]any{
			"request_id":     p.RequestID,
			"tool":           p.Name,
			"command":        cmd, // 命令原文（主参数），PRD F3 审批卡展示
			"args_pattern":   p.CommandPattern,
			"args_digest":    cmd,
			"risk":           p.Risk,
			"reason":         p.Reason,
			"capabilities":   []string{"answerable"},
			"rule_supported": true,
			"options":        p.Options,
		}
		// P0: an approval card must answer "what was I asking the agent to do"
		// and "what is it asking me to allow" without a separate drill-down.
		ctx := b.permissionContext(p.SessionID)
		for k, v := range ctx {
			payload[k] = v
		}
		if payload["question"] == "" || payload["question"] == nil {
			if q, ok := payload["task_prompt"].(string); ok && q != "" {
				payload["question"] = q
			} else if q, ok := payload["session_title"].(string); ok {
				payload["question"] = q
			}
		}
		b.recordUIEvent(UIEvent{Type: "permission_request", Risk: p.Risk, SessionID: p.SessionID, Payload: payload})
	case "session/update":
		// Carry progress content/plan through (vibe-trial R2-F5: the status
		// event used to drop the agent's message text entirely).
		payload := map[string]any{"state": mapUIState(p.Status, p.IsComplete)}
		if p.Content != "" {
			payload["content"] = p.Content
		}
		if p.Plan != "" {
			payload["plan"] = p.Plan
		}
		b.recordUIEvent(UIEvent{Type: "status", SessionID: p.SessionID, Payload: payload})
	case "tool_call/approved", "tool_call/rejected":
		action := "approved"
		if method == "tool_call/rejected" {
			action = "rejected"
		}
		b.recordUIEvent(UIEvent{Type: "tool_call", Risk: p.Risk, SessionID: p.SessionID,
			Payload: map[string]any{"tool": p.Name, "call_id": p.ToolCallID, "action": action}})
	}
}

// permissionContext builds the task/session context carried on a
// permission_request event. Delegates to the store so the live WS enrichment
// and the insert-time DB snapshot (PRD P0-1) share one implementation.
func (b *Bridge) permissionContext(sessionID string) map[string]any {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if b.store == nil || sessionID == "" {
		return map[string]any{}
	}
	return b.store.PermissionContext(ctx, sessionID)
}

// recordPermissionResolved records the human decision as a permission_resolved
// event (spec vocabulary: outcome + rule_scope + decided_by).
func (b *Bridge) recordPermissionResolved(agentKind string, res acpclient.PermissionResolution) {
	scope := "none"
	switch res.Decision {
	case acpclient.DecisionAllowSession:
		scope = "session"
	case acpclient.DecisionAllowAlways, acpclient.DecisionRejectAlways:
		scope = "always"
	}
	outcome := "rejected"
	if res.Outcome == acpclient.OutcomeApproved {
		outcome = "allowed_once"
	}
	b.recordUIEvent(UIEvent{Type: "permission_resolved",
		Agent:     agentRef(agentKind),
		SessionID: b.sessionForRequest(res.RequestID),
		Payload: map[string]any{
			"request_id": res.RequestID,
			"outcome":    outcome,
			"rule_scope": scope,
			"decided_by": "hub",
			"decision":   res.Decision,
			"note":       res.Note,
		}})
}

// sessionForRequest resolves the session behind a permission request uid
// (vibe-trial P1-10: resolved events used to lose the session link).
func (b *Bridge) sessionForRequest(requestUID string) string {
	if b.store == nil {
		return ""
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if pr, err := b.store.GetPermissionRequestByUID(ctx, requestUID); err == nil {
		return pr.SessionID
	}
	return ""
}

// NewBridge creates an empty bridge.
func NewBridge(logger *log.Logger) *Bridge {
	if logger == nil {
		logger = log.Default()
	}
	return &Bridge{
		log:            logger,
		adapters:       map[string]ACPAdapter{},
		subs:           map[chan []byte]struct{}{},
		notified:       map[string]bool{},
		clarifications: map[string]clarificationRef{},
		clarifyBySess:  map[string]string{},
		clarifyWaiters: map[string]bool{},
	}
}

// claimNotification returns true the first time a given (scope, sessionID,
// status) enters a notified state. Terminal statuses clear the matching
// state so a session can be notified again if it resumes.
func (b *Bridge) claimNotification(scope, sessionID, status string, terminal bool) bool {
	if sessionID == "" {
		return false
	}
	key := scope + "|" + sessionID + "|" + status
	b.notifMu.Lock()
	defer b.notifMu.Unlock()
	if b.notified == nil {
		b.notified = map[string]bool{}
	}
	if b.notified[key] {
		return false
	}
	b.notified[key] = true
	if terminal {
		delete(b.notified, "clarification|"+sessionID+"|"+acpclient.StatusAwaitingInput)
		delete(b.clarifyBySess, sessionID)
	}
	return true
}

// RegisterClarificationWaiter marks a clarification request as having a live
// online waiter or connector return path.
func (b *Bridge) RegisterClarificationWaiter(requestID string) {
	if requestID == "" {
		return
	}
	b.notifMu.Lock()
	defer b.notifMu.Unlock()
	if b.clarifyWaiters == nil {
		b.clarifyWaiters = map[string]bool{}
	}
	b.clarifyWaiters[requestID] = true
}

// ClarificationRef resolves a clarification requestId to its session/agent.
func (b *Bridge) ClarificationRef(requestID string) (clarificationRef, bool) {
	b.notifMu.Lock()
	defer b.notifMu.Unlock()
	ref, ok := b.clarifications[requestID]
	return ref, ok
}

// HasClarificationWaiter reports whether a live online waiter or connector
// return path is registered for the clarification requestId.
func (b *Bridge) HasClarificationWaiter(requestID string) bool {
	b.notifMu.Lock()
	defer b.notifMu.Unlock()
	return b.clarifyWaiters[requestID]
}

// RehydrateClarifications rebuilds the in-memory clarification registry from
// the durable UI event log after a daemon restart. The console already
// rebuilds answerable cards from history; without this the server answered
// "unknown clarification request" (404) to a card the user could still fill
// in. Only requests inside the newest 200 events are restored (the same
// window the console replays), and only for sessions that are still
// awaiting_input — a finished/interrupted session must not leave a
// permanently actionable card behind.
func (b *Bridge) RehydrateClarifications(ctx context.Context) {
	if b.store == nil {
		return
	}
	recs, err := b.store.ListUIEventsPage(ctx, 200, "", "", 0)
	if err != nil {
		return
	}
	resolved := map[string]bool{}
	type pendingClar struct{ id, sessionID, agentKind string }
	var pending []pendingClar
	for _, rec := range recs { // newest first
		// recordUIEvent persists the row as {"payload": <event payload>}.
		var wrap struct {
			Payload struct {
				RequestID    string `json:"requestId"`
				RequestIDAlt string `json:"request_id"`
				SessionID    string `json:"sessionId"`
				AgentKind    string `json:"agentKind"`
			} `json:"payload"`
		}
		_ = json.Unmarshal(rec.Payload, &wrap)
		p := wrap.Payload
		id := p.RequestID
		if id == "" {
			id = p.RequestIDAlt
		}
		switch rec.Type {
		case "clarification_resolved":
			if id != "" {
				resolved[id] = true
			}
		case "clarification_request":
			if id == "" || resolved[id] {
				continue
			}
			sid := rec.SessionID
			if sid == "" {
				sid = p.SessionID
			}
			ak := p.AgentKind
			if ak == "" {
				ak = rec.AgentKind
			}
			pending = append(pending, pendingClar{id, sid, ak})
		}
	}
	for _, c := range pending {
		if c.id == "" || c.sessionID == "" {
			continue
		}
		sess, err := b.store.GetSession(ctx, c.sessionID)
		if err != nil || sess == nil || sess.Status != acpclient.StatusAwaitingInput {
			continue
		}
		b.notifMu.Lock()
		if b.clarifications == nil {
			b.clarifications = map[string]clarificationRef{}
		}
		if b.clarifyBySess == nil {
			b.clarifyBySess = map[string]string{}
		}
		if _, exists := b.clarifications[c.id]; !exists {
			b.clarifications[c.id] = clarificationRef{sessionID: c.sessionID, agentKind: c.agentKind}
			b.clarifyBySess[c.sessionID] = c.id
		}
		b.notifMu.Unlock()
	}
}

// ClarificationRequestID returns the active clarification requestId for a
// session (used by hook intake to reuse one stable id across repeated frames).
func (b *Bridge) ClarificationRequestID(sessionID string) string {
	b.notifMu.Lock()
	defer b.notifMu.Unlock()
	return b.clarifyBySess[sessionID]
}

// PublishClarification broadcasts one clarification_request event once per
// session entering awaiting_input, and records the requestId→session mapping.
func (b *Bridge) PublishClarification(sessionID, agentKind, requestID, question, cwd string) {
	if sessionID == "" || !b.claimNotification("clarification", sessionID, acpclient.StatusAwaitingInput, false) {
		return
	}
	if requestID == "" {
		requestID = b.ClarificationRequestID(sessionID)
	}
	if requestID == "" {
		requestID = clarificationRequestID(sessionID)
	}
	if agentKind == "" {
		agentKind = b.agentKindFor(sessionID)
	}
	b.notifMu.Lock()
	if b.clarifications == nil {
		b.clarifications = map[string]clarificationRef{}
	}
	if b.clarifyBySess == nil {
		b.clarifyBySess = map[string]string{}
	}
	b.clarifications[requestID] = clarificationRef{sessionID: sessionID, agentKind: agentKind}
	b.clarifyBySess[sessionID] = requestID
	b.notifMu.Unlock()

	b.broadcast(map[string]any{
		"type":      "clarification_request",
		"ts":        time.Now().Unix(),
		"requestId": requestID,
		"sessionId": sessionID,
		"agentKind": agentKind,
		"question":  question,
		"cwd":       cwd,
	})
	b.recordUIEvent(UIEvent{Type: "clarification_request", SessionID: sessionID,
		Agent: agentRef(agentKind),
		Payload: map[string]any{
			"requestId": requestID, "sessionId": sessionID, "agentKind": agentKind,
			"question": question, "cwd": cwd,
		}})
}

// PublishSessionEnd broadcasts one session_end event for a terminal status,
// deduplicated by sessionId+status, and clears the clarification dedup state.
func (b *Bridge) PublishSessionEnd(sessionID, status, agentKind, summary string) {
	if sessionID == "" || status == "" || !b.claimNotification("session_end", sessionID, status, true) {
		return
	}
	if agentKind == "" {
		agentKind = b.agentKindFor(sessionID)
	}
	b.broadcast(map[string]any{
		"type":      "session_end",
		"ts":        time.Now().Unix(),
		"sessionId": sessionID,
		"status":    status,
		"agentKind": agentKind,
		"summary":   summary,
	})
	b.recordUIEvent(UIEvent{Type: "session_end", SessionID: sessionID,
		Agent: agentRef(agentKind),
		Payload: map[string]any{
			"sessionId": sessionID, "status": status, "agentKind": agentKind,
			"summary": summary,
		}})
}

// clarificationRequestID derives a stable "clr_<hash>" id from sessionId.
func clarificationRequestID(sessionID string) string {
	sum := sha256.Sum256([]byte(sessionID))
	return "clr_" + hex.EncodeToString(sum[:4])
}

// Register installs an adapter under its agent kind.
func (b *Bridge) Register(a ACPAdapter) error {
	kind := a.AgentKind()
	if kind == "" {
		return fmt.Errorf("bridge: adapter kind must not be empty")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, dup := b.adapters[kind]; dup {
		return fmt.Errorf("bridge: adapter %q already registered", kind)
	}
	b.adapters[kind] = a
	b.log.Printf("bridge: registered adapter %q", kind)
	return nil
}

// AgentKinds lists the registered agent kinds.
func (b *Bridge) AgentKinds() []string {
	b.mu.RLock()
	defer b.mu.RUnlock()
	kinds := make([]string, 0, len(b.adapters))
	for k := range b.adapters {
		kinds = append(kinds, k)
	}
	return kinds
}

// adapter returns the adapter for a kind.
func (b *Bridge) adapter(kind string) (ACPAdapter, error) {
	b.mu.RLock()
	defer b.mu.RUnlock()
	a, ok := b.adapters[kind]
	if !ok {
		return nil, fmt.Errorf("no adapter registered for agent kind %q", kind)
	}
	return a, nil
}

// AdapterFor is the exported adapter lookup (hook intake resolves the
// agent-kind adapter before parking the call).
func (b *Bridge) AdapterFor(kind string) (ACPAdapter, error) { return b.adapter(kind) }

// InboundFrame is the wire format of POST /acp/frame.
type InboundFrame struct {
	AgentKind string          `json:"agentKind,omitempty"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params,omitempty"`
}

// DispatchFrame routes an inbound frame to the matching adapter and broadcasts
// the exchange to WS subscribers.
func (b *Bridge) DispatchFrame(f InboundFrame) (json.RawMessage, error) {
	if f.Method == "" {
		return nil, fmt.Errorf("frame: method is required")
	}
	if f.AgentKind == "" {
		f.AgentKind = acpclient.AgentKindClaudeCode
	}
	a, err := b.adapter(f.AgentKind)
	if err != nil {
		return nil, err
	}

	b.broadcast(map[string]any{
		"type":      "frame.in",
		"ts":        time.Now().Unix(),
		"agentKind": f.AgentKind,
		"method":    f.Method,
		"params":    f.Params,
	})
	result, err := a.HandleFrame(f.Method, f.Params)
	if err != nil {
		b.broadcast(map[string]any{
			"type":      "frame.error",
			"ts":        time.Now().Unix(),
			"agentKind": f.AgentKind,
			"method":    f.Method,
			"error":     err.Error(),
		})
		b.recordUIEvent(UIEvent{Type: "error",
			Payload: map[string]any{"message": f.Method + ": " + err.Error()}})
		return nil, err
	}
	b.recordFrameIn(f)
	return result, nil
}

// ResolvePermission forwards a human decision to the adapter that raised the
// request and broadcasts the resolution.
func (b *Bridge) ResolvePermission(agentKind, requestUID string, dec acpclient.PermissionDecision) (acpclient.PermissionResolution, error) {
	if agentKind == "" {
		// The decision API carries no kind — find the owning adapter via the
		// persisted request (request → session → agent_kind). Without this,
		// pendings from non-claude kinds (opencode/hermes/codex) would be
		// unresolvable from the console (defect found by fs-gate test).
		agentKind = b.kindForRequest(requestUID)
	}
	a, err := b.adapter(agentKind)
	if err != nil {
		return acpclient.PermissionResolution{}, err
	}
	res, err := a.ResolvePermission(requestUID, dec)
	if err != nil {
		// A repeated click (second tab / delayed double click) hits an
		// already-resolved row. Keep the adapter contract strict, but make
		// the console path idempotent: return the persisted verdict with
		// AlreadyResolved so the API can answer 409 instead of 500.
		if strings.Contains(err.Error(), "already resolved") && b.store != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			pr, derr := b.store.GetPermissionRequestByUID(ctx, requestUID)
			cancel()
			if derr == nil && pr != nil {
				outcome := acpclient.OutcomeRejected
				if pr.Outcome == acpclient.OutcomeApproved {
					outcome = acpclient.OutcomeApproved
				}
				res = acpclient.PermissionResolution{
					RequestID:       pr.RequestUID,
					Outcome:         outcome,
					Decision:        pr.OptionID,
					Applied:         false,
					AlreadyResolved: true,
					Note:            "request already resolved",
				}
				err = nil
			}
		}
		if err != nil {
			return res, err
		}
	}
	b.broadcast(map[string]any{
		"type":            "permission.resolved",
		"ts":              time.Now().Unix(),
		"agentKind":       agentKind,
		"requestId":       res.RequestID,
		"outcome":         res.Outcome,
		"applied":         res.Applied,
		"decision":        res.Decision,
		"alreadyResolved": res.AlreadyResolved,
	})
	if res.Applied {
		b.recordPermissionResolved(agentKind, res)
		// Scoped allow/deny verdicts create or update policy rules and approval
		// memory inside the adapter. Broadcast so other console tabs refresh
		// their rule/memory views without a manual reload.
		if res.Decision == acpclient.DecisionAllowSession || res.Decision == acpclient.DecisionAllowAlways {
			b.broadcast(map[string]any{"type": "rules.changed", "ts": time.Now().Unix(), "request_id": res.RequestID})
		}
		if res.Decision == acpclient.DecisionAllowAlways || res.Decision == acpclient.DecisionRejectAlways {
			b.broadcast(map[string]any{"type": "approval-memory.changed", "ts": time.Now().Unix(), "request_id": res.RequestID})
		}
	}
	return res, nil
}

// AgentRequest is a Hub-initiated command destined for a connected agent
// (session/new, session/prompt, session/cancel). The stdio connector forwards
// it over the agent's stdin and brings the JSON-RPC response back via
// ResolveAgentResponse.
type AgentRequest struct {
	RequestID string          `json:"requestId"`
	AgentKind string          `json:"agentKind,omitempty"`
	Method    string          `json:"method"`
	Params    json.RawMessage `json:"params,omitempty"`
	CreatedAt int64           `json:"createdAt"`
}

// AgentResponse carries the agent's JSON-RPC answer for an AgentRequest.
type AgentResponse struct {
	RequestID string          `json:"requestId"`
	AgentKind string          `json:"agentKind,omitempty"` // stamped on the resolved event (ENV-1)
	Result    json.RawMessage `json:"result,omitempty"`
	Error     string          `json:"error,omitempty"`
}

// RecordFork publishes the fork lineage as a status event (EVENT_MODEL C5:
// status carries cwd/origin/parent_session_id).
func (b *Bridge) RecordFork(parent, fork *acpclient.Session) {
	b.recordUIEvent(UIEvent{
		Type:      "status",
		SessionID: fork.ID,
		Payload: map[string]any{
			"state":             "idle",
			"cwd":               fork.CWD,
			"origin":            fork.Origin,
			"parent_session_id": fork.ParentSessionID,
		},
	})
}

// TaskEvent publishes one task lifecycle event (EVENT_MODEL v0.2 type
// "task", C6) into the ring and over the live WS feed.
func (b *Bridge) TaskEvent(taskID, action, sessionID, agentKind, title, errText string) {
	e := b.recordUIEvent(UIEvent{
		Type:      "task",
		Agent:     agentRef(agentKind),
		SessionID: sessionID,
		Payload: map[string]any{
			"task_id":    taskID,
			"action":     action,
			"session_id": sessionID,
			"agent_kind": agentKind,
			"title":      title,
			"error":      errText,
		},
	})
	// Live delivery (vibe-trial R2-F2): task events used to reach the open
	// console only after the next /api/events replay.
	b.broadcast(map[string]any{"type": "task.event", "event": e})
}

// SendAgentRequest broadcasts a Hub→agent command on the WS bus. The bus is
// stateless: correlation happens by requestId at the sender.
func (b *Bridge) SendAgentRequest(req AgentRequest) (AgentRequest, error) {
	if req.Method == "" {
		return req, fmt.Errorf("agent request: method is required")
	}
	if req.RequestID == "" {
		uid, err := newAgentRequestID()
		if err != nil {
			return req, err
		}
		req.RequestID = uid
	}
	if req.CreatedAt == 0 {
		req.CreatedAt = time.Now().Unix()
	}
	b.broadcast(map[string]any{
		"type":      "agent.request",
		"ts":        time.Now().Unix(),
		"requestId": req.RequestID,
		"agentKind": req.AgentKind,
		"method":    req.Method,
		"params":    req.Params,
	})
	b.recordUIEvent(UIEvent{Type: "task", Agent: &UIEventAgent{Kind: req.AgentKind, Version: Version, InstanceID: InstanceID()},
		Payload: map[string]any{"action": "dispatch", "method": req.Method, "request_id": req.RequestID}})
	return req, nil
}

// ResolveAgentResponse broadcasts the agent's answer for a pending request.
func (b *Bridge) ResolveAgentResponse(resp AgentResponse) {
	b.broadcast(map[string]any{
		"type":      "agent.response",
		"ts":        time.Now().Unix(),
		"requestId": resp.RequestID,
		"result":    resp.Result,
		"error":     resp.Error,
	})
	b.recordUIEvent(UIEvent{Type: "task",
		Agent:   agentRef(resp.AgentKind),
		Payload: map[string]any{"action": "finished", "request_id": resp.RequestID, "error": resp.Error}})
	// PRD v0.5 O4: persist a resolution marker for clarification requests so
	// a page reload can rebuild the queue without resurrecting answered
	// cards. Clarification ids carry the "clr_" prefix (clarificationRequestID);
	// recording here covers BOTH answer paths (phone/console answer API and
	// the connector's /api/agent-responses).
	if strings.HasPrefix(resp.RequestID, "clr_") {
		// A clarification answer is only "delivered" when a live waiter or
		// connector return path is registered. No error from the local
		// broadcast means the frame was sent, not that an agent received it.
		delivered := b.HasClarificationWaiter(resp.RequestID)
		// R10 (PRD v0.5): persist the answer text inside the resolution
		// marker so a page reload can rebuild the card as a read-only
		// "answered but not delivered" record with its trail intact.
		answer := ""
		if resp.Result != nil {
			var r map[string]string
			if json.Unmarshal(resp.Result, &r) == nil {
				answer = r["answer"]
			}
		}
		sessionID := ""
		if ref, ok := b.ClarificationRef(resp.RequestID); ok {
			sessionID = ref.sessionID
		}
		b.broadcast(map[string]any{
			"type":      "clarification_resolved",
			"ts":        time.Now().Unix(),
			"sessionId": sessionID,
			"requestId": resp.RequestID,
			"delivered": delivered,
		})
		b.recordUIEvent(UIEvent{Type: "clarification_resolved", SessionID: sessionID,
			Agent:   agentRef(resp.AgentKind),
			Payload: map[string]any{"requestId": resp.RequestID, "delivered": delivered, "answer": answer}})
	}
}

// newAgentRequestID generates a random Hub→agent request id.
func newAgentRequestID() (string, error) {
	buf := make([]byte, 8)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("failed to generate agent request id: %w", err)
	}
	return "rq_" + hex.EncodeToString(buf), nil
}

// Subscribe registers a WS event stream; the returned channel receives JSON
// event lines. Unsubscribe by closing via Unsubscribe (the channel is never
// closed by the bridge).
func (b *Bridge) Subscribe() chan []byte {
	ch := make(chan []byte, 64)
	b.subMu.Lock()
	b.subs[ch] = struct{}{}
	b.subMu.Unlock()
	return ch
}

// Unsubscribe removes a subscriber.
func (b *Bridge) Unsubscribe(ch chan []byte) {
	b.subMu.Lock()
	delete(b.subs, ch)
	b.subMu.Unlock()
}

// broadcast fans an event out to all subscribers, dropping events for slow
// consumers rather than blocking adapters. Map events receive a monotonic
// seq and a stable event_id and are buffered for reconnect replay.
func (b *Bridge) broadcast(evt any) {
	var raw []byte
	if m, ok := evt.(map[string]any); ok {
		b.replayMu.Lock()
		b.seq++
		if id, exists := m["event_id"].(string); !exists || id == "" {
			m["event_id"] = newEventID()
		}
		m["seq"] = b.seq
		marshaled, err := json.Marshal(m)
		if err != nil {
			b.replayMu.Unlock()
			return
		}
		raw = append(marshaled, '\n')
		b.replay = append(b.replay, replayFrame{seq: b.seq, raw: append([]byte(nil), raw...)})
		if len(b.replay) > wsReplayCap {
			b.replay = b.replay[len(b.replay)-wsReplayCap:]
		}
		b.replayMu.Unlock()
	} else {
		marshaled, err := json.Marshal(evt)
		if err != nil {
			return
		}
		raw = append(marshaled, '\n')
	}
	b.subMu.Lock()
	defer b.subMu.Unlock()
	for ch := range b.subs {
		select {
		case ch <- raw:
		default:
			// Slow subscriber: drop the event instead of stalling the adapter.
		}
	}
}

// CurrentSeq reports the last seq assigned to a broadcast event.
func (b *Bridge) CurrentSeq() uint64 {
	b.replayMu.Lock()
	defer b.replayMu.Unlock()
	return b.seq
}

// ReplaySince returns raw JSON frames with seq greater than lastSeq, oldest
// first. Returned slices are copies and can be written straight to a WS.
func (b *Bridge) ReplaySince(lastSeq uint64) [][]byte {
	b.replayMu.Lock()
	defer b.replayMu.Unlock()
	out := make([][]byte, 0, len(b.replay))
	for _, f := range b.replay {
		if f.seq <= lastSeq {
			continue
		}
		out = append(out, append([]byte(nil), f.raw...))
	}
	return out
}
