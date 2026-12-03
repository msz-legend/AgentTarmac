# AgentHub

**本地优先的 AI Agent 统一托管与审批网关。** 把 Claude Code / Codex 等 ACP 代理的会话接入一个本地 Hub：统一任务看板、审批门控（含审批记忆）、审计留痕、通知与归档——数据全程不出本机。

- 核心运行时：Go 1.26+，纯 Go SQLite（WAL），零 C 工具链依赖
- 接口：HTTP + WebSocket（默认 `127.0.0.1:8799`）；CLI 使用 daemon Bearer Token，浏览器使用短时会话令牌
- 内嵌 Web 控制台：会话 / 审批队列 / 审批记忆 / 审计 / 事件流；长期令牌不注入 HTML，也不写入浏览器存储
- 平台：Windows 首发(macOS/Linux 理论可用，未验证)

## 快速开始（开箱即用）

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

#### 企业微信通知：两种协议不要混用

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

两个通道共用同一套通知策略：仅高危审批与会话失败即时推送、任务完成可开关、30s 静默窗口、24h 去重；`GET /api/notify/status` 的 `wecom_tail` 只回显 BotID 尾 6 位，Secret 永不外显。官方协议见 `developer.work.weixin.qq.com/document/path/101463`（限频 30 条/分、1000 条/小时，markdown 正文 ≤20480 字节）。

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

## 审批模型（决策 B/C）

| 风险 | 行为 |
|------|------|
| 低危（只读工具/只读命令） | 被动放行，全量留痕 |
| 中危（写文件、非只读命令） | 未命中记忆则进审批队列 |
| 高危（`rm -rf`、`format`、`reg`、`-EncodedCommand`、管道执行、force push…） | **一律拦截**，永不自动放行，不提供永久允许 |

审批选项：`仅本次允许` / `本会话内允许` / `永久允许（需二次确认）` / `仅本次拒绝` / `永久拒绝（需二次确认）`。
永久判决写入 `approval_memory`（键 `(agent_kind, tool, command_pattern)`），后续调用自动套用；控制台可查询、编辑、过滤、导出与撤销。记忆按 agent 类型隔离。

## API 速览

| 端点 | 说明 |
|------|------|
| `GET /healthz` | 存活探针（免鉴权） |
| `POST /api/auth/session` · `POST /api/auth/refresh` · `POST /api/auth/logout` | 一次性 bootstrap code 兑换会话 / 轮转会话 / 退出登录 |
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

### 派发任务的工作目录

- **PC（Electron 桌面壳）**：点「选择目录…」弹系统原生目录选择框（`desktop/preload.js` 通过 `contextBridge` 暴露 `window.tarmac.pickDirectory()`，主进程 `ipcMain.handle("tarmac:pick-directory")` 调 `dialog.showOpenDialog`）。`nodeIntegration: false`、`contextIsolation: true` 不变。
- **Web 端**：浏览器拿不到绝对路径，降级为服务端只读目录浏览器（盘符快捷按钮 → 子目录 → 上级目录 → 「使用此目录」）；也可直接在输入框手打。
- 最近路径同时呈现在输入框的 `datalist` 下拉与「最近路径…」`<select>` 中；派发成功或选目录成功即写回 `recent_cwd.json`，刷新页面后自动预填第一条。

## 架构

```
cmd/agenthubd          daemon：HTTP+WS、短时会话鉴权、OS keyring、内嵌控制台、保留期、通知
cmd/agenthub-connect   stdio↔daemon 连接器（桥接真实 ACP agent）
internal/acpclient     BaseAdapter（Claude Code / Codex）+ 审批门控 + SQLite 状态
internal/server        Bridge（适配器注册/帧分发/WS 广播）+ Web + 飞书 / 企微 + fsbrowser
internal/connector     JSON-RPC over stdio 协议层（含进程内假 agent 集成测试）
desktop/preload.js     Electron contextBridge：原生目录选择框（PC 端）
```

数据模型：`sessions` / `tool_calls` / `permission_requests` / `approval_history` / `approval_memory` / `notifications` / `migrations` 等。

## 开发

```powershell
go build ./... && go vet ./... && go test ./...
```

路线图见 [docs/roadmap.md](docs/roadmap.md)，测试方案见 [docs/TEST_PLAN.md](docs/TEST_PLAN.md)。

## 许可

MIT 许可，见 [LICENSE](LICENSE)。全仓库（daemon / 适配器 / connector / PTY / Web 控制台 / 桌面壳 / 文档）均为 MIT，无商业插件或企业版分层。第三方 vendored 代码的版权声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)；许可说明与商标边界见 [docs/license.md](docs/license.md)。
