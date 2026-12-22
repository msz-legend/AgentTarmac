package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ManagedMarker identifies our hook command inside settings.json / hooks.json
// so uninstall only removes our own entry (E: 参考实现同语义).
const ManagedMarker = "hub-hook"

// statusEventMarker distinguishes the lightweight status-reporting hook
// (Notification / SessionEnd) from the blocking PreToolUse approval hook.
const statusEventMarker = "--status-hook"

// install registers the hook in Claude Code's settings.json (PreToolUse +
// Notification + SessionEnd) or Codex's hooks.json (PermissionRequest),
// merging with unrelated keys.
func install(o options) error {
	command := fmt.Sprintf("%q --url %q --token %q --timeout-ms %d",
		selfPath(), o.url, o.token, o.timeoutMS)
	if o.codex {
		return mergeJSON(codexHooksPath(), map[string]any{
			"PermissionRequest": []any{map[string]any{
				"matcher": "*",
				"hooks":   []any{map[string]any{"type": "command", "command": command, "timeout": int(o.timeoutMS/1000) + 30}},
			}},
		}, "PermissionRequest")
	}
	statusCommand := command + " " + statusEventMarker
	return mergeJSON(ccSettingsPath(), map[string]any{
		"hooks": map[string]any{
			"PreToolUse": []any{map[string]any{
				"matcher": "",
				"hooks":   []any{map[string]any{"type": "command", "command": command}},
			}},
			"Notification": []any{map[string]any{
				"matcher": "agent_needs_input|idle_prompt",
				"hooks":   []any{map[string]any{"type": "command", "command": statusCommand}},
			}},
			"SessionEnd": []any{map[string]any{
				"matcher": "",
				"hooks":   []any{map[string]any{"type": "command", "command": statusCommand}},
			}},
		},
	}, "hooks")
}

// uninstall removes entries whose command contains ManagedMarker.
func uninstall(o options) error {
	if o.codex {
		return purgeJSON(codexHooksPath(), "PermissionRequest")
	}
	return purgeJSON(ccSettingsPath(), "hooks")
}

func selfPath() string {
	exe, err := os.Executable()
	if err != nil {
		return ManagedMarker
	}
	return exe
}

func ccSettingsPath() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".claude", "settings.json")
	}
	return filepath.Join(".claude", "settings.json")
}

func codexHooksPath() string {
	if v := os.Getenv("CODEX_HOME"); v != "" {
		return filepath.Join(v, "hooks.json")
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".codex", "hooks.json")
	}
	return filepath.Join(".codex", "hooks.json")
}

// mergeJSON deep-merges top-level patch keys into the JSON document at path,
// creating it when missing. Each event's hook array is filtered for our own
// managed entries before patching (idempotent install, unrelated keys survive).
func mergeJSON(path string, patch map[string]any, topKey string) error {
	doc := map[string]any{}
	if raw, err := os.ReadFile(path); err == nil {
		if err := json.Unmarshal(raw, &doc); err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}
	}
	if err := purgeManaged(doc, topKey); err != nil {
		return err
	}
	if topKey == "hooks" {
		hooks, ok := doc["hooks"].(map[string]any)
		if !ok {
			hooks = map[string]any{}
			doc["hooks"] = hooks
		}
		patchHooks, _ := patch["hooks"].(map[string]any)
		for event, groups := range patchHooks {
			hooks[event] = groups
		}
	} else {
		doc[topKey] = patch[topKey]
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o600)
}

// purgeJSON removes managed entries under topKey, deleting empty containers.
func purgeJSON(path, topKey string) error {
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	doc := map[string]any{}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("parse %s: %w", path, err)
	}
	if err := purgeManaged(doc, topKey); err != nil {
		return err
	}
	out, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o600)
}

// purgeManaged strips hook entries containing ManagedMarker from the
// document's topKey container.
func purgeManaged(doc map[string]any, topKey string) error {
	// CC: doc.hooks.PreToolUse = [group{matcher, hooks:[{command}]}]
	// CC status: doc.hooks.Notification / doc.hooks.SessionEnd = [group{...}]
	// Codex: doc.PermissionRequest = [group{matcher, hooks:[{command}]}]
	if topKey == "hooks" {
		hooks, ok := doc["hooks"].(map[string]any)
		if !ok {
			return nil
		}
		for _, event := range []string{"PreToolUse", "Notification", "SessionEnd"} {
			purgeManagedGroups(hooks, event)
		}
		return nil
	}
	purgeManagedGroups(doc, topKey)
	return nil
}

func purgeManagedGroups(containerMap map[string]any, key string) {
	container := containerMap[key]
	groups, ok := container.([]any)
	if !ok {
		return
	}
	kept := make([]any, 0, len(groups))
	for _, g := range groups {
		group, _ := g.(map[string]any)
		hooks, _ := group["hooks"].([]any)
		inner := make([]any, 0, len(hooks))
		for _, h := range hooks {
			hook, _ := h.(map[string]any)
			cmd, _ := hook["command"].(string)
			if !containsMarker(cmd) {
				inner = append(inner, h)
			}
		}
		if len(inner) > 0 {
			group["hooks"] = inner
			kept = append(kept, group)
		}
	}
	if len(kept) > 0 {
		containerMap[key] = kept
	} else {
		delete(containerMap, key)
	}
}

func containsMarker(command string) bool {
	return strings.Contains(command, ManagedMarker)
}
