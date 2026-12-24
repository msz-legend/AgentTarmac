package server

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
	"github.com/agenttarmac/agenttarmac/internal/rules"
)

// ---------------------------------------------------------------- response views

// ruleView is the console's rule row. It is shared by the list endpoint, the
// edit response and the CSV export so all three expose the same fields.
type ruleView struct {
	ID          string `json:"id"`
	Tool        string `json:"tool"`
	ArgPattern  string `json:"arg_pattern,omitempty"`
	Scope       string `json:"scope"` // display label: "<effect> · <scope>"
	Effect      string `json:"effect"`
	AgentKind   string `json:"agent_kind,omitempty"`
	SessionID   string `json:"session_id,omitempty"`
	CreatedFrom string `json:"created_from,omitempty"`
	CreatedAt   string `json:"created_at,omitempty"`
}

// approvalMemoryView mirrors acpclient.ApprovalMemory for list/edit/export.
type approvalMemoryView struct {
	ID             int64  `json:"id"`
	AgentKind      string `json:"agentKind"`
	Tool           string `json:"tool"`
	CommandPattern string `json:"commandPattern"`
	Decision       string `json:"decision"`
	Scope          string `json:"scope"`
	ConfirmCount   int    `json:"confirmCount"`
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
}

// approvalView is the structured audit row served by GET /api/approvals.
// Type mirrors the approval source (decisionBy: user/system); the filter
// query `type` matches this field.
type approvalView struct {
	ID                  int64  `json:"id"`
	PermissionRequestID int64  `json:"permissionRequestId"`
	SessionID           string `json:"sessionId,omitempty"`
	Type                string `json:"type,omitempty"`
	Decision            string `json:"decision"`
	DecidedAt           int64  `json:"decidedAt"`
	DecisionBy          string `json:"decisionBy"`
	Notes               string `json:"notes,omitempty"`
}

func scopeLabel(effect, scope string) string { return effect + " · " + scope }

func ruleViewFrom(r rules.Rule) ruleView {
	return ruleView{
		ID:          r.ID,
		Tool:        r.Tool,
		ArgPattern:  r.ArgPattern,
		Scope:       scopeLabel(r.Effect, r.Scope),
		Effect:      r.Effect,
		AgentKind:   r.AgentKind,
		SessionID:   r.SessionID,
		CreatedFrom: r.CreatedFrom,
		CreatedAt:   r.CreatedAt.UTC().Format(time.RFC3339),
	}
}

func approvalMemoryViewFrom(m *acpclient.ApprovalMemory) approvalMemoryView {
	return approvalMemoryView{
		ID:             m.ID,
		AgentKind:      m.AgentKind,
		Tool:           m.Tool,
		CommandPattern: m.CommandPattern,
		Decision:       m.Decision,
		Scope:          m.Scope,
		ConfirmCount:   m.ConfirmCount,
		CreatedAt:      m.CreatedAt,
		UpdatedAt:      m.UpdatedAt,
	}
}

func approvalViewFrom(a *acpclient.ApprovalRecord) approvalView {
	return approvalView{
		ID:                  a.ID,
		PermissionRequestID: a.PermissionRequestID,
		SessionID:           a.SessionID,
		Type:                a.DecisionBy,
		Decision:            a.Decision,
		DecidedAt:           a.DecidedAt,
		DecisionBy:          a.DecisionBy,
		Notes:               a.Notes,
	}
}

func equalFilter(actual, want string) bool {
	return want == "" || strings.EqualFold(actual, want)
}

func containsQuery(q string, parts ...string) bool {
	q = strings.ToLower(strings.TrimSpace(q))
	if q == "" {
		return true
	}
	for _, p := range parts {
		if strings.Contains(strings.ToLower(p), q) {
			return true
		}
	}
	return false
}

// ruleViews applies the shared list/export query filters: tool, scope (raw
// "session"/"always" or the display label), effect, agent_kind and free-text q.
func ruleViews(list []rules.Rule, q url.Values) []ruleView {
	tool, scope, effect := q.Get("tool"), q.Get("scope"), q.Get("effect")
	agentKind, text := q.Get("agent_kind"), q.Get("q")
	out := make([]ruleView, 0, len(list))
	for _, r := range list {
		if !equalFilter(r.Tool, tool) || !equalFilter(r.Effect, effect) || !equalFilter(r.AgentKind, agentKind) {
			continue
		}
		label := scopeLabel(r.Effect, r.Scope)
		if scope != "" && !strings.EqualFold(r.Scope, scope) && !strings.EqualFold(label, scope) {
			continue
		}
		if !containsQuery(text, r.ID, r.Tool, r.ArgPattern, r.Scope, r.Effect, r.AgentKind, r.SessionID, r.CreatedFrom) {
			continue
		}
		out = append(out, ruleViewFrom(r))
	}
	return out
}

// approvalMemoryViews applies the shared list/export filters: agent_kind,
// tool, decision and free-text q.
func approvalMemoryViews(list []*acpclient.ApprovalMemory, q url.Values) []approvalMemoryView {
	agentKind, tool, decision, text := q.Get("agent_kind"), q.Get("tool"), q.Get("decision"), q.Get("q")
	out := make([]approvalMemoryView, 0, len(list))
	for _, m := range list {
		if m == nil {
			continue
		}
		if !equalFilter(m.AgentKind, agentKind) || !equalFilter(m.Tool, tool) || !equalFilter(m.Decision, decision) {
			continue
		}
		if !containsQuery(text, strconv.FormatInt(m.ID, 10), m.AgentKind, m.Tool, m.CommandPattern, m.Decision, m.Scope) {
			continue
		}
		out = append(out, approvalMemoryViewFrom(m))
	}
	return out
}

// approvalViews filters the audit trail. `type` matches the source
// (decisionBy), `decision` matches allow/deny, `q` searches every text field.
func approvalViews(list []*acpclient.ApprovalRecord, q url.Values) []approvalView {
	typ, decision, text := q.Get("type"), q.Get("decision"), q.Get("q")
	out := make([]approvalView, 0, len(list))
	for _, a := range list {
		if a == nil {
			continue
		}
		v := approvalViewFrom(a)
		if !equalFilter(v.Type, typ) || !equalFilter(v.Decision, decision) {
			continue
		}
		if !containsQuery(text, strconv.FormatInt(v.ID, 10), v.SessionID, v.Type, v.Decision, v.DecisionBy, v.Notes) {
			continue
		}
		out = append(out, v)
	}
	return out
}

// ---------------------------------------------------------------- broadcast helper

// broadcastChange publishes a model-change notification. It carries a seq
// because bridge.broadcast stamps one on every map event.
func (s *Server) broadcastChange(kind, id string) {
	if s.bridge == nil {
		return
	}
	evt := map[string]any{"type": kind, "ts": time.Now().Unix()}
	if id != "" {
		evt["id"] = id
	}
	s.bridge.broadcast(evt)
}

// ---------------------------------------------------------------- idempotency

const (
	idempotencyTTL    = 24 * time.Hour
	idempotencyMaxKey = 256
	idempotencyHeader = "Idempotency-Key"
	idempotencyReplay = "Idempotent-Replayed"
)

type idempotencyEntry struct {
	status    int
	body      []byte
	header    http.Header
	createdAt time.Time
	done      chan struct{} // non-nil while the first request is running
}

// capturedResponse buffers the handler's response so the exact status/body
// can be replayed for a repeated Idempotency-Key.
type capturedResponse struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func (c *capturedResponse) Header() http.Header { return c.header }
func (c *capturedResponse) WriteHeader(status int) {
	if c.status == 0 {
		c.status = status
	}
}
func (c *capturedResponse) Write(p []byte) (int, error) {
	if c.status == 0 {
		c.status = http.StatusOK
	}
	return c.body.Write(p)
}

// idempotent adapts withIdempotency into route middleware.
func (s *Server) idempotent(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		s.withIdempotency(w, r, next)
	}
}

// withIdempotency caches a response for requests carrying Idempotency-Key.
// Requests without the header run straight through, preserving old behaviour.
// Concurrent callers with the same key wait for the first one instead of
// racing on the same mutation.
func (s *Server) withIdempotency(w http.ResponseWriter, r *http.Request, next http.HandlerFunc) {
	rawKey := strings.TrimSpace(r.Header.Get(idempotencyHeader))
	if rawKey == "" {
		next(w, r)
		return
	}
	if len(rawKey) > idempotencyMaxKey {
		writeError(w, http.StatusBadRequest, "Idempotency-Key too long")
		return
	}
	// Scope the cache key to the route so the same client key cannot replay
	// one endpoint's response against another endpoint.
	key := r.Method + " " + r.URL.Path + " " + rawKey

	for {
		s.idemMu.Lock()
		now := time.Now()
		for k, e := range s.idem {
			if e.done == nil && now.Sub(e.createdAt) > idempotencyTTL {
				delete(s.idem, k)
			}
		}
		if e, ok := s.idem[key]; ok {
			if e.done != nil {
				ch := e.done
				s.idemMu.Unlock()
				<-ch
				continue
			}
			s.idemMu.Unlock()
			for name, values := range e.header {
				for _, value := range values {
					w.Header().Add(name, value)
				}
			}
			w.Header().Set(idempotencyReplay, "true")
			w.WriteHeader(e.status)
			_, _ = w.Write(e.body)
			return
		}
		e := &idempotencyEntry{done: make(chan struct{}), createdAt: now}
		s.idem[key] = e
		s.idemMu.Unlock()

		rec := &capturedResponse{header: make(http.Header)}
		ch := e.done
		func() {
			defer func() {
				if rec.status == 0 {
					rec.status = http.StatusOK
				}
				e.status = rec.status
				e.body = append([]byte(nil), rec.body.Bytes()...)
				e.header = rec.header.Clone()
				s.idemMu.Lock()
				e.done = nil
				e.createdAt = time.Now()
				s.idemMu.Unlock()
				close(ch)
				if p := recover(); p != nil {
					panic(p)
				}
			}()
			next(rec, r)
		}()

		for name, values := range e.header {
			for _, value := range values {
				w.Header().Add(name, value)
			}
		}
		w.WriteHeader(e.status)
		_, _ = w.Write(e.body)
		return
	}
}

// ---------------------------------------------------------------- CSV export

func exportFormat(r *http.Request) (string, bool) {
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		return "csv", true
	}
	if format == "csv" || format == "json" {
		return format, true
	}
	return "", false
}

// handleRulesExport shares ruleViews with GET /api/rules so exports obey the
// same tool/scope/effect/agent_kind/q filters.
func (s *Server) handleRulesExport(w http.ResponseWriter, r *http.Request) {
	format, ok := exportFormat(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "unsupported export format")
		return
	}
	list, err := s.store.ListRules(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := ruleViews(list, r.URL.Query())
	if format == "json" {
		writeJSON(w, http.StatusOK, map[string]any{"rules": views})
		return
	}
	header := []string{"id", "tool", "arg_pattern", "scope", "effect", "agent_kind", "session_id", "created_from", "created_at"}
	rows := make([][]string, 0, len(views))
	for _, v := range views {
		rows = append(rows, []string{v.ID, v.Tool, v.ArgPattern, v.Scope, v.Effect, v.AgentKind, v.SessionID, v.CreatedFrom, v.CreatedAt})
	}
	writeCSVRows(w, "agenttarmac-rules.csv", header, rows)
}

// handleApprovalMemoryExport mirrors handleRulesExport for approval memory.
func (s *Server) handleApprovalMemoryExport(w http.ResponseWriter, r *http.Request) {
	format, ok := exportFormat(r)
	if !ok {
		writeError(w, http.StatusBadRequest, "unsupported export format")
		return
	}
	list, err := s.store.ListApprovalMemory(r.Context())
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	views := approvalMemoryViews(list, r.URL.Query())
	if format == "json" {
		writeJSON(w, http.StatusOK, map[string]any{"approvalMemory": views})
		return
	}
	header := []string{"id", "agentKind", "tool", "commandPattern", "decision", "scope", "confirmCount", "createdAt", "updatedAt"}
	rows := make([][]string, 0, len(views))
	for _, v := range views {
		rows = append(rows, []string{
			strconv.FormatInt(v.ID, 10), v.AgentKind, v.Tool, v.CommandPattern, v.Decision, v.Scope,
			strconv.Itoa(v.ConfirmCount), strconv.FormatInt(v.CreatedAt, 10), strconv.FormatInt(v.UpdatedAt, 10),
		})
	}
	writeCSVRows(w, "agenttarmac-approval-memory.csv", header, rows)
}

// writeCSVRows writes one header plus all []string rows. Kept separate from
// the simple writeCSV helper to avoid re-building strings at the call site.
// Excel on Windows assumes the local codepage unless the body starts with a
// UTF-8 BOM, which would mangle Chinese rule patterns/memory notes. The BOM is
// emitted by every CSV export; JSON exports deliberately keep raw UTF-8.
func writeCSVRows(w http.ResponseWriter, filename string, header []string, rows [][]string) {
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte{0xEF, 0xBB, 0xBF})
	cw := csv.NewWriter(w)
	_ = cw.Write(header)
	for _, row := range rows {
		_ = cw.Write(row)
	}
	cw.Flush()
}

// ---------------------------------------------------------------- rule editing

// handleUpdateRule edits the mutable fields of one policy rule. Effect is
// restricted to allow (M1) and session-scoped rules must name a session.
// Editing an always rule also re-keys its approval-memory twin.
func (s *Server) handleUpdateRule(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var body struct {
		Tool       *string `json:"tool"`
		ArgPattern *string `json:"arg_pattern"`
		Scope      *string `json:"scope"`
		Effect     *string `json:"effect"`
		AgentKind  *string `json:"agent_kind"`
		SessionID  *string `json:"session_id"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid rule body: "+err.Error())
		return
	}
	old, err := s.store.GetRule(r.Context(), id)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	updated := *old
	if body.Tool != nil {
		updated.Tool = strings.TrimSpace(*body.Tool)
	}
	if body.ArgPattern != nil {
		updated.ArgPattern = strings.TrimSpace(*body.ArgPattern)
	}
	if body.Scope != nil {
		updated.Scope = strings.TrimSpace(*body.Scope)
	}
	if body.Effect != nil {
		updated.Effect = strings.TrimSpace(*body.Effect)
	}
	if body.AgentKind != nil {
		updated.AgentKind = strings.TrimSpace(*body.AgentKind)
	}
	if body.SessionID != nil {
		updated.SessionID = strings.TrimSpace(*body.SessionID)
	}

	if updated.Tool == "" {
		writeError(w, http.StatusBadRequest, "tool is required")
		return
	}
	if updated.Effect != rules.EffectAllow {
		writeError(w, http.StatusBadRequest, "effect must be allow")
		return
	}
	switch updated.Scope {
	case "session":
		if updated.SessionID == "" {
			writeError(w, http.StatusBadRequest, "session_id is required for session scope")
			return
		}
	case "always":
		updated.SessionID = ""
	default:
		writeError(w, http.StatusBadRequest, "scope must be session or always")
		return
	}

	if err := s.store.UpdateRule(r.Context(), &updated); err != nil {
		writeBridgeError(w, err)
		return
	}
	if err := s.syncRuleMemory(r.Context(), old, &updated); err != nil {
		writeError(w, http.StatusInternalServerError, "rule memory sync failed: "+err.Error())
		return
	}
	s.broadcastChange("rules.changed", id)
	if old.Scope == "always" || updated.Scope == "always" {
		s.broadcastChange("approval-memory.changed", id)
	}
	writeJSON(w, http.StatusOK, ruleViewFrom(updated))
}

// syncRuleMemory deletes the old always-rule memory key and upserts the new
// one, so MatchFirst and the memory gate never disagree after an edit.
func (s *Server) syncRuleMemory(ctx context.Context, old, updated *rules.Rule) error {
	var existing *acpclient.ApprovalMemory
	if old.Scope == "always" {
		mem, err := s.store.GetApprovalMemory(ctx, old.AgentKind, old.Tool, old.ArgPattern)
		if err != nil {
			return err
		}
		existing = mem
	}
	if old.Scope == "always" {
		if err := s.store.DeleteApprovalMemoryByKey(ctx, old.AgentKind, old.Tool, old.ArgPattern); err != nil {
			return err
		}
	}
	if updated.Scope != "always" {
		return nil
	}
	confirmCount := 2
	if existing != nil && existing.Decision == "allow" {
		confirmCount = existing.ConfirmCount
	}
	return s.store.UpsertApprovalMemory(ctx, &acpclient.ApprovalMemory{
		AgentKind:      updated.AgentKind,
		Tool:           updated.Tool,
		CommandPattern: updated.ArgPattern,
		Decision:       "allow",
		Scope:          "always",
		ConfirmCount:   confirmCount,
	})
}

// ---------------------------------------------------------------- memory editing

// handleUpdateApprovalMemory edits one verdict row in place. The unique
// (agent_kind, tool, command_pattern) key is checked before the update so a
// collision surfaces as 409 instead of a driver-specific 500.
func (s *Server) handleUpdateApprovalMemory(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid memory id")
		return
	}
	var body struct {
		AgentKind      *string `json:"agentKind"`
		Tool           *string `json:"tool"`
		CommandPattern *string `json:"commandPattern"`
		Decision       *string `json:"decision"`
		Scope          *string `json:"scope"`
		ConfirmCount   *int    `json:"confirmCount"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid approval memory body: "+err.Error())
		return
	}
	old, err := s.store.GetApprovalMemoryByID(r.Context(), id)
	if err != nil {
		writeBridgeError(w, err)
		return
	}
	updated := *old
	if body.AgentKind != nil {
		updated.AgentKind = strings.TrimSpace(*body.AgentKind)
	}
	if body.Tool != nil {
		updated.Tool = strings.TrimSpace(*body.Tool)
	}
	if body.CommandPattern != nil {
		updated.CommandPattern = strings.TrimSpace(*body.CommandPattern)
	}
	if body.Decision != nil {
		updated.Decision = strings.TrimSpace(*body.Decision)
	}
	if body.Scope != nil {
		updated.Scope = strings.TrimSpace(*body.Scope)
	}
	if body.ConfirmCount != nil {
		updated.ConfirmCount = *body.ConfirmCount
	}

	if updated.AgentKind == "" || updated.Tool == "" || updated.CommandPattern == "" {
		writeError(w, http.StatusBadRequest, "agentKind, tool and commandPattern are required")
		return
	}
	if updated.Decision != "allow" && updated.Decision != "deny" {
		writeError(w, http.StatusBadRequest, "decision must be allow or deny")
		return
	}
	if updated.Scope != "" && updated.Scope != "always" && updated.Scope != "session" {
		writeError(w, http.StatusBadRequest, "scope must be always or session")
		return
	}
	if updated.Scope == "" {
		updated.Scope = "always"
	}
	if updated.ConfirmCount < 0 {
		writeError(w, http.StatusBadRequest, "confirmCount must be non-negative")
		return
	}

	dup, err := s.store.GetApprovalMemory(r.Context(), updated.AgentKind, updated.Tool, updated.CommandPattern)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if dup != nil && dup.ID != updated.ID {
		writeError(w, http.StatusConflict, "approval memory key already exists")
		return
	}
	if err := s.store.UpdateApprovalMemory(r.Context(), &updated); err != nil {
		if errors.Is(err, acpclient.ErrNotFound) {
			writeError(w, http.StatusNotFound, err.Error())
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	s.broadcastChange("approval-memory.changed", strconv.FormatInt(id, 10))
	writeJSON(w, http.StatusOK, approvalMemoryViewFrom(&updated))
}
