package acpclient

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// AgentConfig describes one user-registered local Agent. It captures only
// how the Agent's events reach Hub (PRD §3.5); no credentials, no output.
type AgentConfig struct {
	Kind           string `json:"kind"`
	DisplayName    string `json:"displayName"`
	AttachMode     string `json:"attachMode"`
	Enabled        bool   `json:"enabled"`
	ConnectCommand string `json:"connectCommand"`
	HookEvent      string `json:"hookEvent"`
	Status         string `json:"status"` // verified | unverified
	CreatedAt      int64  `json:"createdAt"`
	UpdatedAt      int64  `json:"updatedAt"`
}

const agentConfigCols = `kind, display_name, attach_mode, enabled, connect_command, hook_event, status, created_at, updated_at`

func scanAgentConfig(row interface{ Scan(...any) error }) (*AgentConfig, error) {
	var c AgentConfig
	var enabled int
	err := row.Scan(&c.Kind, &c.DisplayName, &c.AttachMode, &enabled,
		&c.ConnectCommand, &c.HookEvent, &c.Status, &c.CreatedAt, &c.UpdatedAt)
	if err != nil {
		return nil, err
	}
	c.Enabled = enabled != 0
	return &c, nil
}

// UpsertAgentConfig inserts or updates one config row. kind is the primary key.
func (s *Store) UpsertAgentConfig(ctx context.Context, c *AgentConfig) error {
	if strings.TrimSpace(c.Kind) == "" {
		return fmt.Errorf("agent config: kind must not be empty")
	}
	if c.AttachMode != "acp-connector" && c.AttachMode != "hook" {
		return fmt.Errorf("agent config: invalid attachMode %q", c.AttachMode)
	}
	enabled := 0
	if c.Enabled {
		enabled = 1
	}
	status := c.Status
	if status != "verified" && status != "unverified" {
		status = "verified"
	}
	_, err := s.db.ExecContext(ctx, `
INSERT INTO agent_configs (`+agentConfigCols+`)
VALUES (?,?,?,?,?,?,?,?,?)
ON CONFLICT(kind) DO UPDATE SET
    display_name=excluded.display_name, attach_mode=excluded.attach_mode,
    enabled=excluded.enabled, connect_command=excluded.connect_command,
    hook_event=excluded.hook_event, status=excluded.status,
    updated_at=excluded.updated_at`,
		c.Kind, c.DisplayName, c.AttachMode, enabled, c.ConnectCommand, c.HookEvent,
		status, c.CreatedAt, c.UpdatedAt)
	return wrapErr("upsert agent config", err)
}

// GetAgentConfig returns one config by kind.
func (s *Store) GetAgentConfig(ctx context.Context, kind string) (*AgentConfig, error) {
	c, err := scanAgentConfig(s.db.QueryRowContext(ctx,
		`SELECT `+agentConfigCols+` FROM agent_configs WHERE kind=?`, kind))
	if err != nil {
		return nil, wrapErr("get agent config", err)
	}
	return c, nil
}

// ListAgentConfigs returns all configs, newest first.
func (s *Store) ListAgentConfigs(ctx context.Context) ([]*AgentConfig, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+agentConfigCols+` FROM agent_configs ORDER BY created_at DESC, kind`)
	if err != nil {
		return nil, wrapErr("list agent configs", err)
	}
	defer rows.Close()
	out := make([]*AgentConfig, 0)
	for rows.Next() {
		c, err := scanAgentConfig(rows)
		if err != nil {
			return nil, wrapErr("scan agent config", err)
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// UpdateAgentConfigEnabled flips the enabled flag without touching other fields.
func (s *Store) UpdateAgentConfigEnabled(ctx context.Context, kind string, enabled bool) (bool, error) {
	e := 0
	if enabled {
		e = 1
	}
	res, err := s.db.ExecContext(ctx,
		`UPDATE agent_configs SET enabled=?, updated_at=? WHERE kind=?`,
		e, time.Now().Unix(), kind)
	if err != nil {
		return false, wrapErr("update agent config enabled", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// DeleteAgentConfig removes one config row.
func (s *Store) DeleteAgentConfig(ctx context.Context, kind string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM agent_configs WHERE kind=?`, kind)
	if err != nil {
		return false, wrapErr("delete agent config", err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// EnsureAgentConfigExists is a no-op when the row already exists; used to
// distinguish 404 from 409 on the create endpoint.
func (s *Store) EnsureAgentConfigExists(ctx context.Context, kind string) bool {
	var one int
	return s.db.QueryRowContext(ctx,
		`SELECT 1 FROM agent_configs WHERE kind=?`, kind).Scan(&one) == nil
}
