package acpclient

import (
	"context"
	"encoding/json"
	"fmt"
)

// PermissionContext builds the task/session context carried on a
// permission_request event (PRD P0-1). The approval desk uses these fields to
// show the user's original question and the recent conversation instead of a
// bare request id. All lookups are best-effort: a missing DB row never blocks
// the approval prompt. Both the live WS enrichment (server bridge) and the
// insert-time DB snapshot (adapter raise path) derive from this one function.
func (s *Store) PermissionContext(ctx context.Context, sessionID string) map[string]any {
	out := map[string]any{}
	if s == nil || sessionID == "" {
		return out
	}
	if sess, err := s.GetSession(ctx, sessionID); err == nil && sess != nil {
		out["session_title"] = sess.Title
		out["session_cwd"] = sess.CWD
		out["session_status"] = sess.Status
	}
	if tasks, err := s.ListTasks(ctx, ""); err == nil {
		var best *Task
		for _, task := range tasks {
			if task == nil || task.SessionID != sessionID {
				continue
			}
			if best == nil || task.CreatedAt >= best.CreatedAt {
				best = task
			}
		}
		if best != nil {
			out["task_id"] = best.ID
			out["task_prompt"] = best.Prompt
			out["question"] = best.Prompt
		}
	}
	if events, err := s.ListUIEvents(ctx, 12, sessionID); err == nil {
		recent := make([]map[string]any, 0, 6)
		for i := len(events) - 1; i >= 0 && len(recent) < 6; i-- {
			ev := events[i]
			if ev == nil {
				continue
			}
			var p map[string]any
			_ = json.Unmarshal(ev.Payload, &p)
			text := ""
			switch ev.Type {
			case "status":
				if str, ok := p["content"].(string); ok {
					text = str
				}
			case "permission_request":
				tool, _ := p["tool"].(string)
				cmd, _ := p["command"].(string)
				if tool != "" {
					text = "permission_request: " + tool
					if cmd != "" {
						text += " " + cmd
					}
				}
			case "tool_call":
				tool, _ := p["tool"].(string)
				action, _ := p["action"].(string)
				if tool != "" {
					text = "tool_call: " + tool + " " + action
				}
			case "task":
				action, _ := p["action"].(string)
				title, _ := p["title"].(string)
				if title == "" {
					title, _ = p["prompt"].(string)
				}
				if title != "" {
					text = "task: " + action + " " + title
				}
			}
			if text == "" {
				continue
			}
			recent = append(recent, map[string]any{
				"type": ev.Type,
				"ts":   ev.Ts * 1000,
				"text": truncateContext(text, 240),
			})
		}
		out["recent_messages"] = recent
	}
	return out
}

func truncateContext(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// ctxString extracts a string field from a PermissionContext map ("" default).
func ctxString(m map[string]any, key string) string {
	if m == nil {
		return ""
	}
	s, _ := m[key].(string)
	return s
}

// ctxJSON marshals a context field (recent_messages) to its persisted JSON
// form; nil and marshal failures yield "" so the column stays empty.
func ctxJSON(v any) string {
	if v == nil {
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	return string(b)
}

// UndeducibleRequestError rejects a verdict on a recovered permission request
// whose persisted row lacks command context (PRD P0-1: 放行宁可少一个按钮，
// 不可少一条命令). writeBridgeError maps it to 409 with a stable code so the
// console can explain instead of surfacing a generic 500.
type UndeducibleRequestError struct {
	RequestUID    string
	CommandPattern string
	Risk          string
}

func (e *UndeducibleRequestError) Error() string {
	return fmt.Sprintf("resolve permission: request %s lacks command context (raised before restart); refusing to judge on incomplete information", e.RequestUID)
}
