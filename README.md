<p align="center">
  <img src="docs/assets/logo.svg" alt="AgentTarmac 本地优先 AI Agent 审批网关图标" width="112">
</p>

<h1 align="center">AgentTarmac</h1>

<p align="center">
  <strong>本地优先的 AI Agent 统一托管与审批网关。</strong><br>
  让 Claude Code / Codex 等 ACP 代理在你的机器上干活，危险操作先问你，所有动作都留痕。
</p>

<p align="center">
  <img src="https://img.shields.io/badge/Go-1.26%2B-00ADD8?logo=go" alt="Go 1.26 或更高版本">
  <img src="https://img.shields.io/badge/runtime-local%20first-FFB000" alt="本地优先运行时">
  <img src="https://img.shields.io/badge/protocol-ACP-7C3AED" alt="支持 ACP 协议">
  <img src="https://img.shields.io/badge/platform-Windows%20first-1E90FF" alt="Windows 首发">
  <img src="https://img.shields.io/badge/license-MIT-2EA043" alt="MIT 许可">
</p>

<p align="center">
  <img src="docs/assets/hero.svg" alt="AgentTarmac 产品主图：本地 daemon、放行台、任务看板与审批门控" width="900">
</p>

<p align="center">
  <a href="#快速开始"><b>3 分钟上手</b></a> ·
  <a href="#为什么是-agenthub"><b>为什么需要它</b></a> ·
  <a href="#api-速览"><b>API 速览</b></a> ·
  <a href="#常见问题"><b>常见问题</b></a>
</p>

<p align="center">
  <a href="README.en.md">English</a> · <b>简体中文</b> · <a href="README.ja.md">日本語</a>
</p>

---

## 为什么是 AgentTarmac？

Agent 很会干活：读代码、改文件、跑命令、续跑任务。问题是——**它到底改了什么？有没有先问过你？出事能不能倒查？**

AgentTarmac 把这些答案收进一个本地控制台：

- 🛡️ **高危操作一律拦下来**：`rm -rf`、`format`、`reg`、`-EncodedCommand`、管道执行、force push 等永不静默放行；
- 🧠 **审批记忆少打扰**：低危被动留痕，中危先看记忆，高危每次人工确认；
- 🗂️ **会话和任务不再散落**：统一看板里派发、续跑、暂停、过滤、导出；
- 📡 **实时事件流**：判决、通知、规则变更通过 WebSocket 推送；
- 🔒 **数据不出本机**：默认只监听 `127.0.0.1:8799`，SQLite WAL 存储，长期 Token 不注入 HTML；
- 🤖 **多 Agent 接入**：Claude Code / Codex / opencode / hermes 通过 ACP 连接器汇入同一套门控。
- 📱 **手机扫码即连**：Android App 扫二维码完成配对，局域网直连或经自建 relay 中继，出门在外也能看住家里的 Agent。

它更像给本机 Agent 装了一个「带刹车的值班室」：Agent 继续跑，你来决定什么时候踩油门。

## 它能做什么？

### 1. 审批门控：危险动作先停一下

![AgentTarmac 审批风险分层示意图](docs/assets/feature-approval.svg)

审批选项：`仅本次允许` / `本会话内允许` / `永久允许（需二次确认）` / `仅本次拒绝` / `永久拒绝（需二次确认）`。永久判决写入 `approval_memory`，按 `(agent_kind, tool, command_pattern)` 隔离；控制台可查询、编辑、过滤、导出与撤销。

![AgentTarmac 放行台真实界面，展示高危审批卡片与放行操作](docs/assets/console-approval.png)

### 2. 任务看板：派发、暂停、续跑一把抓

![AgentTarmac 任务看板功能示意图](docs/assets/feature-board.svg)

派发时可以选目录、看最近路径、暂停派发后排队等恢复；任务状态、错误原因和会话关联在同一行里看清。

![AgentTarmac 任务看板真实界面，展示任务列表、派发表单与暂停状态](docs/assets/console-board.png)

### 3. 会话中心：所有上下文都在本机

会话列表按状态聚合，支持展开详情、续跑、分叉继续、JSON / Markdown 归档导出；疑似失联与托管会话会明确标注。

![AgentTarmac 会话中心真实界面，展示会话列表与会话详情](docs/assets/console-sessions.png)

### 4. 通知与审计：做完要告诉你，做过要留痕

桌面通知、Service Worker 推送、飞书机器人、企业微信智能机器人 / 群机器人都能配；通知策略统一：高危审批与会话失败即时推送、任务完成可开关、30s 静默窗口、24h 去重。所有判决进入 `approval_history`，可按条件查询与导出。

![AgentTarmac 本地优先架构示意图，展示 daemon、ACP 代理、SQLite 与审计留痕](docs/assets/feature-local.svg)

![AgentTarmac 设置页真实界面，展示通知通道、会话保留期与安全登录状态](docs/assets/console-settings.png)

### 5. 手机配对：扫码接进同一个值班室

手机装 Android App（`android/` 源码构建或 Releases 下载 APK），扫 daemon 签发的配对二维码即可接入控制台。二维码内含稳定 `hubID` 与长寿命配对 secret，入口可以是局域网直连地址，也可以是自建 relay 中继地址——出门在外也能连回家里的 daemon。配对 secret 在手机端保存在 Android Keystore、桌面端经系统凭据库加密，不落明文；控制台执行「重新绑定」即轮转 secret，旧设备立即失效；扫到无效二维码也不会覆盖手机上已保存的可用配对。

## 快速开始

### 方式 A：下载预编译版（免装 Go）

到 [Releases](../../releases) 下载 `AgentTarmac-vX.Y.Z-windows-amd64.zip`，解压后：

```powershell
.\agenthubd.exe
# 控制台会打印一次性 bootstrap code；打开 http://127.0.0.1:8799/ 并输入该码
```

首次启动会生成 daemon API Token 并存入操作系统凭据库（Windows 凭据管理器，服务名 `AgentHub`、用户 `api-token`），不再默认写出 `data\token`。控制台收到 bootstrap code 后兑换为浏览器会话令牌：会话令牌仅保存在 `sessionStorage`，8 小时内有效、24 小时绝对上限，刷新时轮转，退出登录即撤销；daemon 重启会使所有浏览器会话失效。

### 方式 B：源码构建（需 Go 1.26+）

```powershell
# 1. 启动 daemon（Token 存入 OS 凭据库，启动日志打印一次性 bootstrap code）
go build -o agenthubd.exe ./cmd/agenthubd
.\agenthubd.exe

# 2. 打开控制台，输入启动日志中的 bootstrap code
#    http://127.0.0.1:8799/
```

控制台登录连续失败 5 次后按来源 IP 节流 15 分钟；响应同时带 `Retry-After` 与结构化错误，前端会显示本地化倒计时。

可选参数：

| 参数 | 默认 | 说明 |
|------|------|------|
| `-addr` | `127.0.0.1:8799` | 监听地址（默认仅回环） |
| `-data` | `data` | SQLite、审计、通知与状态文件目录（Token 默认不落盘） |
| `-token` / `$AGENTHUB_TOKEN` | OS 凭据库或自动生成 | CLI/connector 使用的 daemon Bearer Token |
| `-bootstrap-code` | 自动生成 | Web 控制台一次性登录码；打印在启动日志，不写入 HTML |
| `-legacy-token-file` | `false` | 兼容旧客户端：额外把 daemon Token 写入 `<data>/token`（0600） |
| `-retention-days` | `90` | 会话保留天数，`0` 关闭清理（决策 G） |
| `-feishu-webhook` / `$AGENTHUB_FEISHU_WEBHOOK` | 空 | 飞书自定义机器人 webhook（决策 F） |
| `-feishu-secret` / `$AGENTHUB_FEISHU_SECRET` | 空 | 飞书机器人加签密钥 |
| `-wecom-aibot-id` / `$AGENTHUB_WECOM_AIBOT_ID` | 空 | 企微**智能机器人** BotID（长连接通道，推荐） |
| `-wecom-aibot-secret` / `$AGENTHUB_WECOM_AIBOT_SECRET` | 空 | 企微智能机器人 Secret |
| `-wecom-aibot-chat-id` / `$AGENTHUB_WECOM_AIBOT_CHAT_ID` | 空 | 目标会话：单聊填 userid，群聊填 chatid |
| `-wecom-aibot-chat-type` / `$AGENTHUB_WECOM_AIBOT_CHAT_TYPE` | `1` | `1`=单聊 / `2`=群聊 / `0`=省略字段 |
| `-wecom-webhook` / `$AGENTHUB_WECOM_WEBHOOK` | 空 | 企微**群机器人**完整 Webhook URL（旧通道） |

已有的明文 `<data>/token` 会在启动时自动迁移到 OS 凭据库并删除原文件；如迁移失败会保留原文件并告警。仅显式传入 `-legacy-token-file` 时才会继续写明文 Token 文件。可用 `AGENTHUB_KEYRING_SERVICE` 改变凭据库服务名（测试/多实例场景）。

<details>
<summary><b>企业微信通知：两种协议不要混用</b></summary>

企业微信有两套互不相通的机器人协议，配置错会分别报 `93000: invalid webhook url` 或 `853000: invalid bot_id or secret`：

| | 智能机器人（长连接，推荐） | 群机器人（Webhook） |
|---|---|---|
| 凭据 | BotID + Secret | Webhook URL（含 `key=`） |
| 协议 | `wss://openws.work.weixin.qq.com`：`aibot_subscribe` → `aibot_send_msg` | `POST https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=...` |
| 参数 | `-wecom-aibot-*` 四个 | `-wecom-webhook` |
| 前置 | 用户需先在目标会话给机器人发过至少一条消息 | 无 |

```powershell
$env:AGENTHUB_WECOM_AIBOT_ID       = '<BotID>'
$env:AGENTHUB_WECOM_AIBOT_SECRET   = '<Secret>'
$env:AGENTHUB_WECOM_AIBOT_CHAT_ID  = '<userid 或 chatid>'
$env:AGENTHUB_WECOM_AIBOT_CHAT_TYPE = '1'   # 单聊
.\agenthubd.exe
# 控制台「设置 → 通知」点测试，或：
# POST /api/notify/test   → {"channel":"wecom","ok":true}
```

两个通道共用同一套通知策略；`GET /api/notify/status` 的 `wecom_tail` 只回显 BotID 尾 6 位，Secret 永不外显。官方协议见 `developer.work.weixin.qq.com/document/path/101463`（限频 30 条/分、1000 条/小时，markdown 正文 ≤20480 字节）。

</details>

### 接入真实 Agent（stdio 连接器）

```powershell
go build -o agenthub-connect.exe ./cmd/agenthub-connect

# CLI/connector 使用 daemon Bearer Token：来自 -token、$AGENTHUB_TOKEN 或 OS 凭据库
$env:AGENTHUB_TOKEN = '<daemon token>'
.\agenthub-connect.exe npx -y @zed-industries/claude-code-acp
```

连接器行为：Hub→agent 命令（`session/new` / `session/prompt` / `session/cancel`）经 WS `agent.request` 事件转发到 agent stdin；agent 的通知落库为帧；agent 主动发起的 `session/request_permission` 走 Hub 审批流水线，人工判决自动映射回 agent 自己的选项 id。`fs/*`、`terminal/*` 等客户端能力 v1 明确拒绝（不挂起）。

### 桌面客户端（Electron）

见 [`desktop/README.md`](desktop/README.md)：`npm install && npm start` 自动拉起 daemon，并用一次性 bootstrap code（或已有 daemon Token）自动兑换浏览器短时会话；无需手工粘贴长期 Token。

### 手机接入（Android App）

```powershell
# 1. 构建手机端（android/ 目录，需 Android SDK 与 Gradle）
gradle :app:assembleRelease

# 2. 可选：自建 relay 中继（生产环境须 TLS；开发可用 -insecure 明文）
go build -o agenthub-relay.exe ./cmd/agenthub-relay
.\agenthub-relay.exe -addr :18888 -token <relay-token> -insecure

# 3. daemon 外拨注册到 relay（默认关闭；URL 里的 hub id 与 daemon 身份自动对齐）
.\agenthubd.exe -relay "ws://<relay-host>:18888/relay/hub/<hubID>?token=<relay-token>"

# 4. 手机 App 扫控制台「扫码配对」的二维码，选择直连或 relay 入口
```

手机端不持有长期 daemon Token：配对成功换取独立的配对 secret 与短时会话；secret 只在控制台轮转，重绑后旧 secret 返回 401（rebound）。

## 审批模型（决策 B/C）

| 风险 | 行为 |
|------|------|
| 低危（只读工具/只读命令） | 被动放行，全量留痕 |
| 中危（写文件、非只读命令） | 未命中记忆则进审批队列 |
| 高危（`rm -rf`、`format`、`reg`、`-EncodedCommand`、管道执行、force push…） | **一律拦截**，永不自动放行，不提供永久允许 |

审批选项和审批记忆如上所述。记忆按 agent 类型隔离，避免「Claude 的允许误伤 Codex」。

## API 速览

| 端点 | 说明 |
|------|------|
| `GET /healthz` | 存活探针（免鉴权） |
| `POST /api/auth/session` · `POST /api/auth/refresh` · `POST /api/auth/logout` | 一次性 bootstrap code 兑换会话 / 轮转会话 / 退出登录 |
| `GET /api/pairing/qr` · `POST /api/auth/pair` · `POST /api/pairing/rebind` | 手机配对二维码 / 配对 secret 兑换会话 / 轮转 secret（旧设备立即失效） |
| `GET /openapi.json` | 全量 OpenAPI 3.1 接口描述（`scripts/gen-openapi.mjs` 生成，测试保证与路由零漂移） |
| `GET /` + `/ws` | Web 控制台 / 实时事件流（WS 支持 `lastSeq` 增量回放） |
| `POST /acp/frame` | 入站 ACP 帧 `{agentKind, method, params}` |
| `POST /api/agent-requests` → `POST /api/agent-requests/{id}/response` | Hub→agent 命令总线（连接器消费） |
| `POST /api/permission-requests/{id}/decision` | 审批判决（`confirm=true` 为二次确认；支持 `Idempotency-Key`） |
| `GET /api/sessions` / `GET /api/sessions/{id}/export` | 会话列表 / 归档导出（JSON、Markdown） |
| `GET /api/rules` · `GET /api/rules/export` · `PUT/DELETE /api/rules/{id}` | 审批规则查询 / CSV 导出 / 编辑 / 删除（支持过滤与幂等） |
| `GET /api/approval-memory` · `GET /api/approval-memory/export` · `PUT/DELETE /api/approval-memory/{id}` | 审批记忆查询 / CSV 导出 / 编辑 / 删除（支持过滤与幂等） |
| `GET /api/approvals` / `GET /api/notifications` | 判决审计 / 通知记录 |
| `GET /api/notify/status` / `POST /api/notify/test` | 通知通道状态 / 外发测试（企微·飞书） |
| `POST /api/tasks` · `POST /api/sessions/{id}/continue` | 任务派发 / 会话续跑 |
| `GET /api/sessions/{id}/terminal-ws` | 内嵌终端（WebSocket + PTY，Windows） |
| `GET /api/fs/roots` · `GET /api/fs/list?path=` | 服务端只读目录浏览（Web 端选目录降级路径） |
| `GET /api/fs/recent` · `POST /api/fs/recent` | 最近工作目录记忆（最多 8 条，落盘 `<data>/recent_cwd.json`） |

除 `GET /healthz`、静态资源和登录入口外，API 与 WS 均需鉴权：CLI/connector 用 `Authorization: Bearer <daemon token>`（WS 也支持 `?token=`），浏览器用 bootstrap code 兑换得到的短时会话令牌。CSV 导出带 UTF-8 BOM，便于 Excel 正确识别中文。可重复提交的操作（审批判决、规则/记忆删除与编辑）支持 `Idempotency-Key`，配合 WS `lastSeq` 重放与事件去重处理断线重连；多个浏览器标签通过 `BroadcastChannel` 同步审批与规则变更。

<details>
<summary><b>派发任务的工作目录怎么选？</b></summary>

- **PC（Electron 桌面壳）**：点「选择目录…」弹系统原生目录选择框（`desktop/preload.js` 通过 `contextBridge` 暴露 `window.tarmac.pickDirectory()`，主进程 `ipcMain.handle("tarmac:pick-directory")` 调 `dialog.showOpenDialog`）。`nodeIntegration: false`、`contextIsolation: true` 不变。
- **Web 端**：浏览器拿不到绝对路径，降级为服务端只读目录浏览器（盘符快捷按钮 → 子目录 → 上级目录 → 「使用此目录」）；也可直接在输入框手打。
- 最近路径同时呈现在输入框的 `datalist` 下拉与「最近路径…」`<select>` 中；派发成功或选目录成功即写回 `recent_cwd.json`，刷新页面后自动预填第一条。

</details>

## 架构

```text
cmd/agenthubd          daemon：HTTP+WS、短时会话鉴权、OS keyring、内嵌控制台、保留期、通知
cmd/agenthub-connect   stdio↔daemon 连接器（桥接真实 ACP agent）
internal/acpclient     BaseAdapter（Claude Code / Codex）+ 审批门控 + SQLite 状态
internal/server        Bridge（适配器注册/帧分发/WS 广播）+ Web + 飞书 / 企微 + fsbrowser
internal/connector     JSON-RPC over stdio 协议层（含进程内假 agent 集成测试）
cmd/agenthub-relay     公网中继：hub 外拨注册，手机经中继入口回连（PRD D8，默认关闭）
internal/relay         relay 拨号器（hub 端）与中继服务端
android/               手机瘦客户端：扫码配对、错误恢复壳、审批通知（Android App）
desktop/preload.js     Electron contextBridge：原生目录选择框（PC 端）
```

数据模型：`sessions` / `tool_calls` / `permission_requests` / `approval_history` / `approval_memory` / `notifications` / `migrations` 等。

## 常见问题

<details>
<summary><b>浏览器为什么还要输入 bootstrap code？不能直接用 Token 吗？</b></summary>

不能。长期 daemon Token 只给 CLI 和连接器用；浏览器拿到的是一次性 code 兑换的短时会话令牌，存在 `sessionStorage`，刷新即轮转、登出即撤销、daemon 重启即失效。这样即使页面被注入，也拿不到长期 Token。

</details>

<details>
<summary><b>高危操作真的不能永久放行吗？</b></summary>

不能。高危规则设计为「永不自动放行、不提供永久允许」。中危操作可以写入审批记忆，减少重复确认；记忆按 agent 类型隔离并可在控制台撤销。

</details>

<details>
<summary><b>换手机或怀疑配对泄露怎么办？</b></summary>

在控制台执行「重新绑定」即可轮转配对 secret：旧设备立即失效（401 rebound），新设备用新二维码重新配对；不影响已登录的浏览器会话，也不打断正在执行的任务。

</details>

<details>
<summary><b>macOS / Linux 能用吗？</b></summary>

代码理论上可跑，但当前只在 Windows 做过首发验证；PTY 内嵌终端等能力目前面向 Windows。未经平台验证前，请按「实验性支持」看待。

</details>

<details>
<summary><b>数据会上传吗？</b></summary>

不会。daemon 默认只监听 `127.0.0.1:8799`，会话、审计、审批记忆都在本机 SQLite；通知只在你显式配置 webhook / BotID 后外发对应消息。

</details>

## 开发

```powershell
go build ./... && go vet ./... && go test ./...
node scripts/gen-openapi.mjs          # 路由变更后重新生成 /openapi.json
gradle :app:testDebugUnitTest         # 在 android/ 目录：Android 端 JVM 测试
node qa/fake-phone.mjs pair <hubUrl> <apiToken>   # 无真机模拟手机配对全流程（QA）
```

文档地图见 [STATUS.md](STATUS.md)；路线图见 [docs/roadmap.md](docs/roadmap.md)；优化跟踪见 [docs/optimization-tracker.md](docs/optimization-tracker.md)；测试方案与自动化覆盖现状见 [docs/TEST_PLAN.md](docs/TEST_PLAN.md)。

## 许可

MIT 许可，见 [LICENSE](LICENSE)。全仓库（daemon / 适配器 / connector / PTY / Web 控制台 / 桌面壳 / 文档）均为 MIT，无商业插件或企业版分层。第三方 vendored 代码的版权声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)；许可说明与商标边界见 [docs/license.md](docs/license.md)。
