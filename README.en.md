<p align="center">
  <img src="docs/assets/logo.svg" alt="AgentHub — a local-first approval gateway for AI agents" width="112">
</p>

<h1 align="center">AgentHub</h1>

<p align="center">
  <strong>Local-first hosting and approval gateway for AI agents.</strong><br>
  Let Claude Code / Codex and other ACP agents work on your machine — risky actions stop for your approval, and every action is recorded.
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go" alt="Go 1.26 or newer">
  <img src="https://img.shields.io/badge/runtime-local%20first-FFB000" alt="Local-first runtime">
  <img src="https://img.shields.io/badge/protocol-ACP-7C3AED" alt="Speaks the ACP protocol">
  <img src="https://img.shields.io/badge/platform-Windows%20first-1E90FF" alt="Windows first">
  <img src="https://img.shields.io/badge/license-MIT-2EA043" alt="MIT license">
</p>

<p align="center">
  <img src="docs/assets/hero.svg" alt="AgentHub product overview: local daemon, approval desk, task board and gated approvals" width="900">
</p>

<p align="center">
  <a href="#quick-start"><b>3-minute setup</b></a> ·
  <a href="#why-agenthub"><b>Why it exists</b></a> ·
  <a href="#api-at-a-glance"><b>API</b></a> ·
  <a href="#faq"><b>FAQ</b></a>
</p>

<p align="center">
  <b>English</b> · <a href="README.md">简体中文</a> · <a href="README.ja.md">日本語</a>
</p>

---

## Why AgentHub?

Agents are good at work: reading code, editing files, running commands, continuing tasks. The question is — **what exactly did it change? Did it ask you first? Can you trace it after something goes wrong?**

AgentHub collects those answers into one local console:

- 🛡️ **High-risk actions always stop**: `rm -rf`, `format`, `reg`, `-EncodedCommand`, piped execution, force push and similar are never silently approved.
- 🧠 **Approval memory cuts the noise**: low risk is recorded passively, medium risk consults memory first, high risk is confirmed by a human every single time.
- 🗂️ **Sessions and tasks in one place**: dispatch, continue, pause, filter and export from a single board.
- 📡 **Live event stream**: decisions, notifications and rule changes are pushed over WebSocket.
- 🔒 **Data never leaves the box**: listens on `127.0.0.1:8799` only, stores in SQLite WAL, and never injects the long-lived token into HTML.
- 🤖 **Many agents, one gate**: Claude Code / Codex / opencode / hermes all connect through ACP connectors.

Think of it as a "duty room with brakes" for the agents on your machine: they keep working, you decide when to accelerate.

## What it does

### 1. Approval gating: risky actions pause first

![AgentHub approval risk tiers](docs/assets/feature-approval.svg)

Approval choices: `Allow once` / `Allow for this session` / `Always allow (needs re-confirmation)` / `Reject once` / `Always reject (needs re-confirmation)`. Permanent decisions are written to `approval_memory`, scoped by `(agent_kind, tool, command_pattern)`, and can be queried, edited, filtered, exported and revoked from the console.

![AgentHub approval desk showing a high-risk approval card](docs/assets/console-approval.png)

### 2. Task board: dispatch, pause, continue

![AgentHub task board](docs/assets/feature-board.svg)

Pick a working directory at dispatch time, reuse recent paths, and pause dispatch to queue work until you resume. Status, error reason and the linked session are shown in one row.

![AgentHub task board with task list, dispatch form and paused state](docs/assets/console-board.png)

### 3. Session center: every context stays local

Sessions are grouped by status with expandable details, continue, fork-and-continue, and JSON / Markdown archive export. Suspected-orphan and managed sessions are clearly marked.

![AgentHub session center with a session list and details](docs/assets/console-sessions.png)

### 4. Notifications and audit: tell you when done, record what was done

Desktop notifications, Service Worker push, Feishu bots, WeCom AI bots and group bots are all configurable, under one policy: high-risk approvals and session failures are pushed immediately, task completion is a switch, a 30s silent window and 24h de-duplication apply. Every decision lands in `approval_history` and can be queried and exported.

![AgentHub local-first architecture: daemon, ACP agents, SQLite and audit trail](docs/assets/feature-local.svg)

![AgentHub settings page: notification channels, retention and login status](docs/assets/console-settings.png)

## Quick start

### Option A: download a prebuilt binary (no Go required)

Grab `AgentTarmac-vX.Y.Z-windows-amd64.zip` from [Releases](../../releases), unzip it, then:

```powershell
.\agenthubd.exe
# the console prints a one-time bootstrap code; open http://127.0.0.1:8799/ and enter it
```

On first start the daemon generates an API token and stores it in the OS keyring (Windows Credential Manager, service `AgentHub`, user `api-token`); `data\token` is no longer written by default. The bootstrap code is exchanged for a browser session token: the session token lives only in `sessionStorage`, is valid for 8 hours with a 24-hour absolute cap, rotates on refresh, and is revoked on logout. A daemon restart invalidates all browser sessions.

### Option B: build from source (Go 1.26+)

```powershell
# 1. start the daemon (token goes to the OS keyring; startup log prints a one-time bootstrap code)
go build -o agenthubd.exe ./cmd/agenthubd
.\agenthubd.exe

# 2. open the console and enter the bootstrap code from the startup log
#    http://127.0.0.1:8799/
```

Five consecutive failed logins throttle that source IP for 15 minutes; the response carries both `Retry-After` and a structured error, and the front end shows a localized countdown.

Optional flags:

| Flag | Default | Description |
|------|---------|-------------|
| `-addr` | `127.0.0.1:8799` | Listen address (loopback only by default) |
| `-data` | `data` | Directory for SQLite, audit, notifications and state files (token is not persisted by default) |
| `-token` / `$AGENTHUB_TOKEN` | OS keyring or auto-generated | Daemon Bearer token used by CLI/connectors |
| `-bootstrap-code` | auto-generated | One-time Web console login code; printed at startup, never written into HTML |
| `-legacy-token-file` | `false` | Compatibility: also write the daemon token to `<data>/token` (0600) |
| `-retention-days` | `90` | Session retention in days, `0` disables cleanup (decision G) |
| `-feishu-webhook` / `$AGENTHUB_FEISHU_WEBHOOK` | empty | Feishu custom bot webhook (decision F) |
| `-feishu-secret` / `$AGENTHUB_FEISHU_SECRET` | empty | Feishu bot signing secret |
| `-wecom-aibot-id` / `$AGENTHUB_WECOM_AIBOT_ID` | empty | WeCom **AI bot** BotID (long connection, recommended) |
| `-wecom-aibot-secret` / `$AGENTHUB_WECOM_AIBOT_SECRET` | empty | WeCom AI bot secret |
| `-wecom-aibot-chat-id` / `$AGENTHUB_WECOM_AIBOT_CHAT_ID` | empty | Target conversation: userid for a DM, chatid for a group |
| `-wecom-aibot-chat-type` / `$AGENTHUB_WECOM_AIBOT_CHAT_TYPE` | `1` | `1`=DM / `2`=group / `0`=omit the field |
| `-wecom-webhook` / `$AGENTHUB_WECOM_WEBHOOK` | empty | WeCom **group bot** full webhook URL (legacy channel) |

An existing plaintext `<data>/token` is migrated into the OS keyring at startup and deleted; if migration fails the file is kept with a warning. A plaintext token file is written only when `-legacy-token-file` is passed explicitly. Use `AGENTHUB_KEYRING_SERVICE` to change the keyring service name (tests, multiple instances).

<details>
<summary><b>WeCom notifications: do not mix the two protocols</b></summary>

WeCom has two incompatible bot protocols; mixing them up yields `93000: invalid webhook url` or `853000: invalid bot_id or secret`:

| | AI bot (long connection, recommended) | Group bot (webhook) |
|---|---|---|
| Credentials | BotID + Secret | Webhook URL (contains `key=`) |
| Protocol | `wss://openws.work.weixin.qq.com`: `aibot_subscribe` → `aibot_send_msg` | `POST https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...` |
| Flags | the four `-wecom-aibot-*` | `-wecom-webhook` |
| Prerequisite | the user must have sent at least one message to the bot in the target conversation | none |

```powershell
$env:AGENTHUB_WECOM_AIBOT_ID       = '<BotID>'
$env:AGENTHUB_WECOM_AIBOT_SECRET   = '<Secret>'
$env:AGENTHUB_WECOM_AIBOT_CHAT_ID  = '<userid or chatid>'
$env:AGENTHUB_WECOM_AIBOT_CHAT_TYPE = '1'   # DM
.\agenthubd.exe
# console: Settings → Notifications → Test, or:
# POST /api/notify/test   → {"channel":"wecom","ok":true}
```

Both channels share the same notification policy; `wecom_tail` from `GET /api/notify/status` only echoes the last 6 characters of the BotID and the secret is never revealed. See the official protocol at `developer.work.weixin.qq.com/document/path/101463` (rate limit 30/min, 1000/hour, markdown body ≤20480 bytes).

</details>

### Connecting a real agent (stdio connector)

```powershell
go build -o agenthub-connect.exe ./cmd/agenthub-connect

# CLI/connectors use the daemon Bearer token: from -token, $AGENTHUB_TOKEN or the OS keyring
$env:AGENTHUB_TOKEN = '<daemon token>'
.\agenthub-connect.exe npx -y @zed-industries/claude-code-acp
```

Connector behaviour: hub→agent commands (`session/new` / `session/prompt` / `session/cancel`) are forwarded to the agent's stdin as WS `agent.request` events; agent notifications are persisted as frames; an agent-initiated `session/request_permission` goes through the hub approval pipeline and the human decision is mapped back onto the agent's own option ids. Client capabilities such as `fs/*` and `terminal/*` are explicitly rejected in v1 (never left hanging).

### Desktop client (Electron)

See [`desktop/README.md`](desktop/README.md): `npm install && npm start` starts the daemon automatically and exchanges a one-time bootstrap code (or an existing daemon token) for a short browser session — no manual pasting of the long-lived token.

## Approval model (decisions B/C)

| Risk | Behaviour |
|------|-----------|
| Low (read-only tools/commands) | Approved passively, fully recorded |
| Medium (file writes, non-read-only commands) | Enters the approval queue when memory misses |
| High (`rm -rf`, `format`, `reg`, `-EncodedCommand`, piped execution, force push…) | **Always blocked**, never auto-approved, no "always allow" |

Approval choices and memory work as described above. Memory is scoped per agent kind so a "Claude allow" never leaks into Codex.

## API at a glance

| Endpoint | Description |
|----------|-------------|
| `GET /healthz` | Liveness probe (no auth) |
| `POST /api/auth/session` · `POST /api/auth/refresh` · `POST /api/auth/logout` | Exchange one-time bootstrap code / rotate session / log out |
| `GET /` + `/ws` | Web console / live event stream (WS supports `lastSeq` replay) |
| `POST /acp/frame` | Inbound ACP frame `{agentKind, method, params}` |
| `POST /api/agent-requests` → `POST /api/agent-requests/{id}/response` | Hub→agent command bus (consumed by connectors) |
| `POST /api/permission-requests/{id}/decision` | Approval decision (`confirm=true` for re-confirmation; supports `Idempotency-Key`) |
| `GET /api/sessions` / `GET /api/sessions/{id}/export` | Session list / archive export (JSON, Markdown) |
| `GET /api/rules` · `GET /api/rules/export` · `PUT/DELETE /api/rules/{id}` | Approval rule query / CSV export / edit / delete (filtering and idempotency supported) |
| `GET /api/approval-memory` · `GET /api/approval-memory/export` · `PUT/DELETE /api/approval-memory/{id}` | Approval memory query / CSV export / edit / delete |
| `GET /api/approvals` / `GET /api/notifications` | Decision audit / notification records |
| `GET /api/notify/status` / `POST /api/notify/test` | Notification channel status / outbound test (WeCom · Feishu) |
| `POST /api/tasks` · `POST /api/sessions/{id}/continue` | Dispatch a task / continue a session |
| `GET /api/sessions/{id}/terminal-ws` | Embedded terminal (WebSocket + PTY, Windows) |
| `GET /api/fs/roots` · `GET /api/fs/list?path=` | Server-side read-only directory browsing (Web fallback for directory picking) |
| `GET /api/fs/recent` · `POST /api/fs/recent` | Recent working directory memory (up to 8, stored in `<data>/recent_cwd.json`) |

Except for `GET /healthz`, static assets and the login entry point, the API and WS require authentication: CLI/connectors use `Authorization: Bearer <daemon token>` (WS also accepts `?token=`), browsers use the short-lived session token exchanged from the bootstrap code. CSV exports carry a UTF-8 BOM so Excel renders Chinese correctly. Repeatable operations (approval decisions, rule and memory deletion/editing) support `Idempotency-Key`; together with WS `lastSeq` replay and event de-duplication they cover reconnects. Multiple browser tabs sync approvals and rule changes over `BroadcastChannel`.

<details>
<summary><b>How do I choose the working directory for a task?</b></summary>

- **PC (Electron shell)**: "Choose directory…" opens the native directory dialog (`desktop/preload.js` exposes `window.tarmac.pickDirectory()` through `contextBridge`; `ipcMain.handle("tarmac:pick-directory")` in the main process calls `dialog.showOpenDialog`). `nodeIntegration: false` and `contextIsolation: true` stay as they are.
- **Web**: browsers cannot hand out absolute paths, so the console degrades to a server-side read-only directory browser (drive shortcuts → subdirectories → parent → "Use this directory"); you can also type the path directly.
- Recent paths appear both in the input's `datalist` and in the "Recent paths…" `<select>`; a successful dispatch or directory pick writes back to `recent_cwd.json` and prefills the first entry after a reload.

</details>

## Architecture

```text
cmd/agenthubd          daemon: HTTP+WS, short-lived session auth, OS keyring, embedded console, retention, notifications
cmd/agenthub-connect   stdio↔daemon connector (bridges real ACP agents)
internal/acpclient     BaseAdapter (Claude Code / Codex) + approval gating + SQLite state
internal/server        Bridge (adapter registry/frame dispatch/WS broadcast) + Web + Feishu / WeCom + fsbrowser
internal/connector     JSON-RPC over stdio protocol layer (with in-process fake-agent integration tests)
desktop/preload.js     Electron contextBridge: native directory dialog (PC side)
```

Data model: `sessions` / `tool_calls` / `permission_requests` / `approval_history` / `approval_memory` / `notifications` / `migrations` and related tables.

## FAQ

<details>
<summary><b>Why does the browser still ask for a bootstrap code? Can't it just use the token?</b></summary>

No. The long-lived daemon token is for CLI and connectors only; the browser gets a short-lived session token exchanged from a one-time code, stored in `sessionStorage`, rotated on refresh, revoked on logout and invalidated by a daemon restart. That way even an injected page cannot exfiltrate the long-lived token.

</details>

<details>
<summary><b>Can high-risk actions ever be allowed permanently?</b></summary>

No. High-risk rules are designed as "never auto-approved, no permanent allow". Medium-risk actions can be stored in approval memory to reduce repeated confirmation; memory is scoped per agent kind and can be revoked from the console.

</details>

<details>
<summary><b>Does it run on macOS / Linux?</b></summary>

The code should run, but only Windows has been validated for the first release; features such as the embedded PTY terminal are currently Windows-facing. Treat other platforms as experimental until verified.

</details>

<details>
<summary><b>Is any data uploaded?</b></summary>

No. The daemon listens on `127.0.0.1:8799` only, and sessions, audit and approval memory live in a local SQLite file. Notifications leave the machine only as the messages you explicitly configure via webhook / BotID.

</details>

## Development

```powershell
go build ./... && go vet ./... && go test ./...
```

Roadmap: [docs/roadmap.md](docs/roadmap.md). Test plan: [docs/TEST_PLAN.md](docs/TEST_PLAN.md).

## License

MIT, see [LICENSE](LICENSE). The whole repository (daemon / adapters / connector / PTY / Web console / desktop shell / docs) is MIT, with no commercial plugins or enterprise tiers. Third-party vendored notices are in [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md); licensing notes and trademark boundaries are in [docs/license.md](docs/license.md).
