// Command hub-hook is the Go single-file hook injector (PRD D6: 用户机器
// 零运行时依赖). One binary, two roles:
//
//	hub-hook                — run as a Claude Code PreToolUse hook (stdin JSON
//	                          in, allow JSON/exit 0 or deny/exit 2 out; every
//	                          non-low-risk call is forwarded to the Hub and
//	                          blocks until the human verdict arrives; fails
//	                          closed when the Hub is unreachable)
//	hub-hook install        — register/unregister the hook in Claude Code's
//	hub-hook uninstall        settings.json (or Codex's hooks.json with
//	                          --codex), preserving unrelated keys
//
// Options: --url / $AGENTHUB_URL (default http://127.0.0.1:8799), --token /
// $AGENTHUB_TOKEN, --timeout-ms / $AGENTHUB_TIMEOUT_MS, --codex.
package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/tls"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	managedMarker = "hub-hook"
	lowRiskTools  = "Read,Grep,Glob,LS,TodoRead,TodoWrite,NotebookRead"
)

type options struct {
	url       string
	token     string
	timeoutMS int
	codex     bool
	status    bool
}

func opts() options {
	// Accept both `hub-hook install --url …` and `hub-hook --url … install`:
	// split argv into a leading subcommand (if present) and flags, then parse
	// the flags with a FlagSet over the remainder.
	args := os.Args[1:]
	sub := ""
	if len(args) > 0 && (args[0] == "install" || args[0] == "uninstall") {
		sub = args[0]
		args = args[1:]
	}
	var o options
	fs := flag.NewFlagSet("hub-hook", flag.ContinueOnError)
	fs.StringVar(&o.url, "url", envOr("AGENTHUB_URL", "http://127.0.0.1:8799"), "Hub address")
	fs.StringVar(&o.token, "token", envOr("AGENTHUB_TOKEN", ""), "Hub access token")
	fs.IntVar(&o.timeoutMS, "timeout-ms", atoiOr(envOr("AGENTHUB_TIMEOUT_MS", "600000"), 600000), "verdict wait deadline")
	fs.BoolVar(&o.codex, "codex", false, "install/uninstall the Codex PermissionRequest hook")
	fs.BoolVar(&o.status, "status-hook", false, "report Claude Code Notification / SessionEnd status events")
	_ = fs.Parse(args)
	subcommand = sub
	return o
}

// subcommand holds the leading positional subcommand ("" = hook role).
var subcommand string

func envOr(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func atoiOr(s string, def int) int {
	n := 0
	if _, err := fmt.Sscanf(s, "%d", &n); err != nil || n <= 0 {
		return def
	}
	return n
}

func main() {
	o := opts()
	switch subcommand {
	case "install":
		if err := install(o); err != nil {
			fail("install: %v", err)
		}
		fmt.Println("AgentTarmac hook installed")
		return
	case "uninstall":
		if err := uninstall(o); err != nil {
			fail("uninstall: %v", err)
		}
		fmt.Println("AgentTarmac hook removed")
		return
	case "":
		if o.status {
			runStatusHook(o)
		} else {
			runHook(o)
		}
	default:
		fail("unknown subcommand %q", subcommand)
	}
}

// runHook is the PreToolUse / PermissionRequest role.
func runHook(o options) {
	raw := readStdin()
	var input struct {
		ToolName string `json:"tool_name"`
		Tool     string `json:"tool"`
	}
	_ = json.Unmarshal(raw, &input)
	tool := input.ToolName
	if tool == "" {
		tool = input.Tool
	}
	if tool == "" || isLowRisk(tool) {
		allow("AgentTarmac: low-risk tool")
	}

	payload := map[string]any{
		"session_id":  jsonPath(raw, "session_id"),
		"tool":        tool,
		"tool_name":   tool,
		"args_digest": digest(raw),
		"cwd":         jsonPath(raw, "cwd"),
		"agent_kind":  agentKind(o),
	}
	if command := jsonPath(raw, "tool_input.command"); command != "" {
		payload["command"] = command
	}
	if fp := jsonPath(raw, "tool_input.file_path"); fp != "" {
		payload["file_path"] = fp
	}
	if fp := jsonPath(raw, "tool_input.path"); fp != "" && jsonPath(raw, "file_path") == "" {
		payload["file_path"] = fp
	}
	body, _ := json.Marshal(payload)

	client := &http.Client{
		Timeout: time.Duration(o.timeoutMS) * time.Millisecond,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(o.url, "/")+"/api/hook/intake", bytes.NewReader(body))
	if err != nil {
		deny("AgentTarmac: request build failed: " + err.Error())
	}
	req.Header.Set("Content-Type", "application/json")
	if o.token != "" {
		req.Header.Set("Authorization", "Bearer "+o.token)
	}
	resp, err := client.Do(req)
	if err != nil {
		deny(fmt.Sprintf("AgentTarmac: hub unreachable (%s): %v", o.url, err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		text, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		deny(fmt.Sprintf("AgentTarmac: hub intake failed %d %s", resp.StatusCode, text))
	}
	var decision struct {
		Outcome   string `json:"outcome"`
		RuleScope string `json:"rule_scope"`
		Note      string `json:"note"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&decision); err != nil {
		deny("AgentTarmac: hub returned an unreadable verdict")
	}
	if decision.Outcome == "allowed_once" {
		scope := ""
		if decision.RuleScope != "" && decision.RuleScope != "none" {
			scope = fmt.Sprintf(" (rule_scope=%s)", decision.RuleScope)
		}
		note := ""
		if decision.Note != "" {
			note = " — " + decision.Note
		}
		allow("AgentTarmac: allowed" + scope + note)
	}
	deny("AgentTarmac: denied" + noteSuffix(decision.Note))
}

// runStatusHook reports Claude Code Notification / SessionEnd events to the
// daemon's /api/hook/intake endpoint without blocking the agent.
func runStatusHook(o options) {
	raw := readStdin()
	eventName := jsonPath(raw, "hook_event_name")
	eventType := "clarification"
	if eventName == "SessionEnd" {
		eventType = "session_end"
	}
	payload := map[string]any{
		"eventType":  eventType,
		"session_id": jsonPath(raw, "session_id"),
		"cwd":        jsonPath(raw, "cwd"),
		"agent_kind": agentKind(o),
		"question":   jsonPath(raw, "message"),
	}
	if eventType == "session_end" {
		payload["status"] = statusForSessionEnd(jsonPath(raw, "reason"))
		delete(payload, "question")
	}
	body, _ := json.Marshal(payload)
	client := &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS12},
		},
	}
	req, err := http.NewRequest(http.MethodPost, strings.TrimRight(o.url, "/")+"/api/hook/intake", bytes.NewReader(body))
	if err != nil {
		fmt.Fprintln(os.Stderr, "AgentTarmac: status request build failed:", err)
		os.Exit(0)
	}
	req.Header.Set("Content-Type", "application/json")
	if o.token != "" {
		req.Header.Set("Authorization", "Bearer "+o.token)
	}
	resp, err := client.Do(req)
	if err != nil {
		fmt.Fprintln(os.Stderr, "AgentTarmac: status report failed:", err)
		os.Exit(0)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
}

func statusForSessionEnd(reason string) string {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "error", "failure", "failed":
		return "failed"
	default:
		return "completed"
	}
}

func noteSuffix(note string) string {
	if note == "" {
		return ""
	}
	return " — " + note
}

func agentKind(o options) string {
	if o.codex {
		return "codex"
	}
	return "claude_code"
}

func allow(reason string) {
	out, _ := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "allow",
			"permissionDecisionReason": reason,
		},
	})
	fmt.Println(string(out))
	os.Exit(0)
}

func deny(reason string) {
	fmt.Fprintln(os.Stderr, reason)
	out, _ := json.Marshal(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":            "PreToolUse",
			"permissionDecision":       "deny",
			"permissionDecisionReason": reason,
		},
	})
	fmt.Println(string(out))
	os.Exit(2) // Claude Code's "block this tool call" signal — fail closed
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "hub-hook: "+format+"\n", args...)
	os.Exit(1)
}

func readStdin() []byte {
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, 1<<20))
	if err != nil {
		return nil
	}
	return raw
}

// digest returns a stable identity for one tool invocation. Claude Code may
// invoke PreToolUse twice for the same tool call (permission probe + actual
// execution) with slightly different envelope fields; hashing the full stdin
// JSON produced two distinct ids and therefore duplicate approvals. Hash only
// the stable tool payload so both invocations collapse to one Hub request.
func digest(raw []byte) string {
	var input map[string]any
	if json.Unmarshal(raw, &input) != nil {
		sum := sha256.Sum256(raw)
		return fmt.Sprintf("%x", sum[:])
	}
	tool, _ := input["tool_name"].(string)
	if tool == "" {
		tool, _ = input["tool"].(string)
	}
	stable := map[string]any{
		"tool_name":  tool,
		"tool_input": input["tool_input"],
	}
	body, err := json.Marshal(stable)
	if err != nil {
		sum := sha256.Sum256(raw)
		return fmt.Sprintf("%x", sum[:])
	}
	sum := sha256.Sum256(body)
	return fmt.Sprintf("%x", sum[:])
}

// jsonPath reads "a.b.c" paths from the hook input without panicking on
// missing keys.
func jsonPath(raw []byte, path string) string {
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	cur := m
	parts := strings.Split(path, ".")
	for i, p := range parts {
		v, ok := cur[p]
		if !ok {
			return ""
		}
		if i == len(parts)-1 {
			s, _ := v.(string)
			return s
		}
		next, ok := v.(map[string]any)
		if !ok {
			return ""
		}
		cur = next
	}
	return ""
}

func isLowRisk(tool string) bool {
	for _, t := range strings.Split(lowRiskTools, ",") {
		if strings.EqualFold(strings.TrimSpace(t), tool) {
			return true
		}
	}
	return false
}
