# PRD · 全 Agent 会话事件提示与手机操作闭环（优化版 v0.5）

- 版本：v0.5（基于 v0.4 + 2026-12-22 最新未提交实现切片 A/B/C 的走查优化，待评审）
- 日期：2026-12-22
- 基线：`docs/PRD-external-session-governance.md` v0.4；代码基线 HEAD `958fe4c` + 未提交改动（12 files, +1134/-67）
- 术语：全文统一称 **AgentTarmac**；代码中的历史标识符（`agenthubd`、`agenthub-connect`、`AGENTHUB_TOKEN`、`AgentHubBridge`）保留实际名称，不重命名。
- 判断依据：本文所有"现状"结论均来自实际代码/文档；无法确认处标「待确认」，不臆造已实现能力。
- 需求原文（v0.5 触发）：「prd按照最新的来做」——以最新 PRD 与最新代码为准，走查点击路线、提出可执行优化点、产出优化后 PRD。

---

## 第 1 步 · 现状梳理（后续判断的依据）

### 1.1 功能模块清单与边界

| 模块 | 做什么 | 不做什么 | 代码位置 |
|---|---|---|---|
| M1 会话事件规范化 | 把 ACP `session/update` 与 hook 上报归一为 `permission_request` / `clarification_request` / `session_end` 三类事件，持久化 + WS 广播 | 不改写 agent 协议、不按 kind 分支提示逻辑 | `internal/server/bridge.go`、`server.go:244-290`、`console.go:930-1050` |
| M2 放行台（审批） | 手机 heads-up → 放行/拒绝 → gate 判决回传 → agent 继续 | 不重做审批、不改 10min fail-closed 超时 | `adapter.go:1081-1120`、`index.html:1792-1814`、Android `ApprovalNotifier` |
| M3 澄清提示（新增切片） | `awaiting_input` 或 hook `Notification` → 澄清卡片 + 手机通知 → 回答提交 | 不实现 agent 侧 `ask_user`/`elicit` 协议扩展；在线送达能力待确认 | `bridge.go:416-560`、`server.go:748-775`、`index.html:2055-2140` |
| M4 会话结束提示（新增切片） | 终态 `completed/failed/closed` → 手机通知 → 点击直达会话详情 | 不推动执行（只读提醒）、不做会话治理 | `server.go:255-290`、`index.html:2191-2208`、Android `MainActivity` |
| M5 本地 Agent 配置接入 | 设置页登记 kind / displayName / attachMode / connectCommand / hookEvent / enabled，CRUD + 持久化为配置表，广播 `agent-configs.changed` | 不做自动发现、不启动/停止 agent 进程、不存凭据与输出 | `internal/acpclient/agent_config.go`、`db_init.go:113-127`、`console.go:192-330`、`index.html:708-746` |
| M6 Top 7 优先名单 | 静态展示 OpenRouter Top 7 与官方接入路径，5/7 已打通、pi/Strix 标"待确认" | 不引入第三方开源 adapter、不把名单写死为可注册项 | `console.go:192-201`（`agentConfigRoster`）、`index.html` roster 面板 |
| M7 手机通知与点击路由 | `AgentHubBridge` 三类通知方法 → `ApprovalNotifier` → `MainActivity.consumeNotificationIntent` 按 event_type 直达放行台/澄清卡片/会话详情 | 不做会话续跑/终止、不新增免鉴权入口 | `AgentHubBridge.java`、`ApprovalNotifier.java`、`MainActivity.java:192-262,438-455` |

### 1.2 页面结构（`internal/server/web/index.html` 8 个视图）

`board` / `desk`（放行台，含澄清卡片）/ `sessions` / `terminal` / `tasks` / `stream` / `rules` / `settings`（设置页新增三个面板：本地 Agent 接入、Top 7 名单、添加配置，`index.html:708-746`）。

### 1.3 接口结构（本次新增/相关，`internal/server/server.go:344-417`）

| 方法 | 路径 | 作用 |
|---|---|---|
| GET | `/api/agent-configs` | 列出配置行 + 静态 roster |
| POST | `/api/agent-configs` | 新增配置（kind 空/重复/attachMode 非法 → 明确错误码；hook 强制 `unverified`） |
| PUT | `/api/agent-configs/{kind}` | 改 displayName/enabled/connectCommand/hookEvent，广播变更 |
| DELETE | `/api/agent-configs/{kind}` | 删配置（幂等重放 `alreadyDeleted`） |
| POST | `/api/clarifications/{id}/answer` | 提交澄清回答，广播 `agent.response`，返回 `delivered` |
| POST | `/api/hook/intake` |  Blocks 类审批 + 新增 `eventType=clarification/session_end` 状态事件分流 |
| POST/GET | `/api/permission-requests/{id}/decision`、`/api/events`、`/api/agents`、`/ws` | 既有审批/事件/代理列表/实时通道 |

hook 侧：`hub-hook install` 向 Claude Code `settings.json` 写 `PreToolUse` + `Notification(matcher=agent_needs_input|idle_prompt)` + `SessionEnd`，命令带 `--status-hook`（`cmd/hub-hook/install.go:16-48`、`main.go:187-241`）；Codex 仍只写 `PermissionRequest`（D5 决策：Codex 状态事件待确认）。

### 1.4 主要数据流

```
[外部 Agent] ── ACP 帧 / hook POST ──▶ daemon adapter ──▶ Bridge 规范化 + 去重
   ├── permission_request ──▶ gate(规则/记忆/风险/人) ──▶ WS ──▶ Web 放行台 ──▶ Bridge ──▶ 手机通知
   ├── clarification_request ──▶ WS ──▶ Web 澄清卡片 ──▶ Bridge ──▶ 手机通知 ──▶ 回答 POST ──▶ agent.response
   └── session_end ──▶ WS ──▶ Web status ──▶ Bridge ──▶ 手机通知 ──▶ 点击直达会话详情
[设置页] ── /api/agent-configs CRUD ──▶ agent_configs 表 ──▶ broadcast agent-configs.changed
```

### 1.5 一段简短现状说明

审批链路已闭环；本次切片 A/B/C 已把"澄清 + 会话结束"两类提醒从 0 补到"代码存在"，并新增了配置表与 Top 7 名单展示。但**三处核心链路尚未真正打通**：① 配置"启用/停用"只写库不注册 adapter，登记≠接入；② 澄清回答的 `delivered` 在生产代码里恒为 `false`（`RegisterClarificationWaiter` 仅在测试调用），回答无法送达在线 agent；③ 会话结束通知因状态映射（`mapState` 把终态折叠为 `finished`）与 `session_end` 事件未在 `wsToEvent` 映射，导致 `completed/closed` 场景不触发手机通知。此外名单与配置表割裂、通知正文未截断等体验/安全问题一并纳入优化。

---

## 第 2 步 · 按真实用户点击路线走查

### 路线 A · 首次进入 → 设置 → 添加配置 → 启用 → 回看

1. 打开 AgentTarmac 控制台，点侧栏「设置」→ `setView("settings")` 触发 `refreshAgentConfigs()`（`index.html:3142`），拉取 `/api/agent-configs` 渲染三个面板。
2. 浏览 Top 7 名单：看到 Hermes 2.25T/22.1%/verified、pi 2.12T/42.9%/待确认……Codex 85.8%/verified（静态 roster，`console.go:192-201`）。
   - **卡点 A1**：名单行只读，已打通的 5 个（如 Kilo Code）仍需手填 kind 与连接命令；pi/Strix 标"待确认"但无"评估/添加"入口。**当前**：名单是纯展示；**问题**：名单与配置表割裂，用户不知道"看到了然后做什么"；**改成**：名单每行提供「添加配置」按钮，预填官方 kind/命令；**为什么**：减少手填错误，落实"名单=优先支持"的产品意图。
3. 在「添加配置」表单填 kind/displayName/attachMode/connectCommand/hookEvent/enabled → 提交。
   - **卡点 A2**：`attachMode` 切换时 `connectCommand`/`hookEvent` 两个字段始终显示，无必填/互斥说明；hook 模式后端强制 `status=unverified`（`console.go:255-257`）但前端未解释含义。**当前**：字段平铺；**问题**：用户填错或以为 hook 模式支持三类事件；**改成**：按 attachMode 条件显示字段，hook 模式显示"仅审批可感知"提示；**为什么**：避免错误预期。
4. 提交成功 → 配置表出现一行，显示 status pill（verified / "事件暂不能被感知"），点「启用/停用」切换。
   - **卡点 A3（P0）**：`handleCreateAgentConfig`/`handleUpdateAgentConfig` 只写 SQLite + broadcast，**没有任何 `Bridge.Register` 调用**（`console.go:210-330`，删除函数注释甚至写明"Bridge has no Remove"）。真正让事件进来的只有外部 `agenthub-connect -agent-kind xxx` 进程自行注册。**当前**：启用按钮给了"已接入"的错觉，`GET /api/agents` 不会出现该 kind；**问题**：断链——登记不等于接入；**改成**：明确"配置=登记+连接说明"，设置页显示"未连接/已连接"（读 `/api/agents`），PRD 措辞从"启用即注册"改为"启用=允许该 kind 的事件进入提示链路"；**为什么**：消除虚假状态，与代码事实一致。
5. 回看：删除配置后，删除函数注释承认 adapter 未注销（在途事件继续）。**当前**：删除≠断连；**问题**：与用户预期不符；**改成**：在设置页说明"删除仅移除登记，已运行 connector 需自行停止"；**为什么**：状态诚实。

### 路线 B · Agent 会话澄清 → 手机通知 → 点开 → 回答 → 回看

1. 终端会话进入 `awaiting_input`：`EmitFrame` 生成 `clarification_request`（`server.go:255-272`）或 hook `Notification` 经 `/api/hook/intake` 分流（`console.go:930-950`）。
2. 桌面 WS 收到 `clarification_request` → `onClarification()`（`index.html:1702-1712`）→ 内存 `S.clarifications` 存卡片 + `AgentHubBridge.notifyClarification` → 手机 heads-up「需要澄清」。
3. 手机点通知 → `MainActivity.consumeNotificationIntent` 识别 `event_type=clarification` → `runOnPageReady("__agenthubOpenClarification(requestId)")` → 桌面切 `desk` 视图、高亮卡片。
   - **卡点 B1（P1）**：`__agenthubOpenClarification` 依赖内存 `S.clarifications`；daemon 重启或手机重连回放后，澄清卡片未从历史事件恢复（`onClarification` 只在实时 WS 调用，`loadEventHistory(true)` 不重建 clarifications）。**当前**：点通知可能 toast"该澄清请求已不在列表中"；**问题**：断链；**改成**：从历史 `clarification_request` 事件重建 `S.clarifications`；**为什么**：通知与卡片必须一致。
4. 手机上填回答 → `submitClarification` → `POST /api/clarifications/{id}/answer` → 后端 `ResolveAgentResponse` 广播 `agent.response`，返回 `delivered`。
   - **卡点 B2（P0）**：`RegisterClarificationWaiter` 在生产代码里**从未被调用**（grep 仅 `clarification_events_test.go:175` 测试调用）→ `HasClarificationWaiter(requestID)` 恒 `false` → `delivered=false` → 卡片永远显示"回答已记录，但原进程已断开，可能无法生效"（`index.html:2100-2115`）。即使 agent 在线也是失败文案。**当前**：恒失败提示；**问题**：状态不一致 + 回答实际未送达；**改成**：在发布澄清时注册 waiter（若 agent 支持回答回传），否则明确降级为"仅记录"并改文案为"已记录，等待 agent 侧支持"；**为什么**：不伪造送达。
   - **卡点 B3**：`ResolveAgentResponse` 用 `clr_<hash>` requestId 广播，而 ACP 等待方 waiter 以 agent 原始 requestId 注册，二者不匹配 → 即便注册 waiter 也需确认回传键一致性。**待确认**：agent 侧能否消费该回答（PRD §8.3）。
5. 回看：卡片显示回答文本与结果（黄字警告）。

### 路线 C · 会话结束 → 手机通知 → 点开 → 查看

1. ACP 终态帧：`EmitFrame` 处理 `completed/failed/closed` → `PublishSessionEnd`（`server.go:274-288`）；hook `SessionEnd` → `handleHookStatusEvent` → `PublishSessionEnd`。
2. `PublishSessionEnd` 广播 `type:"session_end"`（`bridge.go:520-540`）；Web `wsToEvent` **没有** `session_end` 分支 → 该帧被丢弃（`index.html:1719-1762`）。
3. 另一条路径 `session/update` 终态 → `wsToEvent` 转为 `type:"status"` → `onEvent` 调 `notifySessionEnd(e)`（`index.html:1831`）。
   - **卡点 C1（P0）**：`notifySessionEnd` 用 `p.state || p.status` 判断，而 `p.state` 是 `mapState` 折叠后的 `finished/failed/...`（`index.html:1867-1871`），白名单是 `completed/failed/closed` → `completed/closed` 被 `return`，**只有 failed 可能触发**；`isComplete` 布尔在 `wsToEvent` 中未从 status 推导。**当前**：完成/关闭不提醒；**问题**：核心功能缺失；**改成**：判断改用原始 `p.status`，并给 `wsToEvent` 增加 `session_end` 映射；**为什么**：三类终态都要覆盖。
4. 手机点通知 → `__agenthubOpenSession(sessionId)` → `setView("sessions")` + `openSessionDetail`（`index.html:3200+`）。
   - **卡点 C2（P1）**：通知正文 `summary` 直接取 `p.content`（agent 输出全文，`server.go:280-283`、`index.html:2204`）传给手机 `setContentText`，与 PRD §6.1"不含输出"冲突；**改成**：服务端 `snippet(p.Content, 120)` 截断；**为什么**：防数据泄露。

### 路线 D · 审批（已闭环，复用）

手机 heads-up「待放行」→ 点开直达放行台 → 放行/拒绝 → `ResolvePermission` 回传 → agent 继续。异常：daemon 重启后判决落库但回传通道丢失，按 §4.3 只提示"可能未生效"，本 PRD 不重做。

### 路线 E · 异常退出 / 回看

- 手机离线 / 通知未授权：回前台 `__agenthubWake()` 重连补拉；未授权引导系统设置。
- daemon 重启：`clarifications` 内存映射丢失 → 回答变"仅记录"；`notified` 内存去重表丢失 → 可能重复通知（需确认 replay 窗口）。
- 配置删除后在途事件：按 §5 走完，不追溯撤回。

---

## 第 3 步 · 优化点清单（按优先级，≤10 条）

> "必须修改"=不改则核心承诺不成立；"可选优化"=体验/一致性提升。标注「新增」的项不属于对现状的优化。

| # | 级别 | 类型 | 绑定路径步骤 | 优化点（当前 → 问题 → 改成 → 为什么） |
|---|---|---|---|---|
| O1 | **P0** | 必须修改 | A-4 | 配置启用不注册 adapter：当前只写库+broadcast，改成明确"登记≠接入"并显示连接状态、修正 PRD 措辞；因为用户被"启用"误导 |
| O2 | **P0** | 必须修改 | B-4 | 澄清回答 delivered 恒 false：当前 waiter 生产代码未注册，改成注册 waiter 或明确降级文案；因为伪造送达是不可接受的 |
| O3 | **P0** | 必须修改 | C-1~3 | 会话结束通知 completed/closed 不触发：当前用折叠后的 `p.state` 判断且 `session_end` 帧未映射，改成用原始 `p.status` 判断 + `wsToEvent` 新增 `session_end` 分支；因为三类终态都要覆盖 |
| O4 | P1 | 必须修改 | B-3 | 澄清卡片重连后丢失：当前只存内存、历史回放不重建，改成从历史 `clarification_request` 事件重建 `S.clarifications`；因为通知与卡片必须一致 |
| O5 | P1 | 必须修改 | A-2 | 配置表单字段不联动：当前 attachMode 切换不隐藏无关字段、hook 无"仅审批"提示，改成条件显示+说明；因为避免错误预期 |
| O6 | P1 | 必须修改 | A-2 | 名单与配置表割裂：当前 roster 只读、已打通项仍需手填，改成名单行「添加配置」预填官方 kind/命令；因为落实"优先支持"意图 |
| O7 | P1 | 必须修改 | C-4 | 会话结束通知正文含输出全文：当前直接传 `p.content`，改成服务端 `snippet(120)`；因为 §6.1 不泄露输出 |
| O8 | P2 | 可选优化 | B/C 通知管理 | 三类通知共用单一渠道：当前不可分别静音，改成按类型拆渠道（需 Android 清单/渠道 ID 变更）；因为用户可能只想关"会话结束" |
| O9 | P2 | 可选优化 | A-4 错误 | `agentConfigError` 兼容 4 套错误码别名，后端只返回 3 种；收敛为单一约定；因为降低维护成本 |
| N1 | 新增 | **新增需求**（非优化） | — | pi/Strix 官方路径评估与 rpc/MCP 桥接：需评审是否新增协议，不在本 PRD 实现；因为受"仅官方路径"约束，当前 5/7≈59.0% 未达 80% |

---

## 第 4 步 · 优化后的 PRD

### 4.1 背景与目标

**背景**：用户电脑上运行多种 Agent（已接入 Claude Code / Codex / OpenCode / Hermes，按 OpenRouter Top 7 已打通 Kilo Code / DeepSeek Harness），很多会话非 AgentTarmac 发起。用户希望审批、需要澄清、会话结束三类事件都能触达 AgentTarmac 并推手机，手机可操作推动任务。v0.4 已定义范围，本次切片 A/B/C 已落地代码，但走查发现三处核心链路断点（O1/O2/O3），需修正后才能交付。

**目标**：① 感知所有 Agent 会话；② 三类事件进入 AgentTarmac；③ 推送手机并操作闭环；④ 按 OpenRouter 80% 使用量优先支持头部 Agent（当前 5/7≈59.0%，缺口见 N1）；⑤ 所有优化点可验收、不臆造能力。

**非目标**：全流程会话管理、进程接管、continue/terminal 控制、agent 侧 `ask_user`/`elicit` 扩展、自动发现 Agent、第三方开源 adapter、改动网络绑定与授权模型、hook fail-closed 语义与 10min 超时。

### 4.2 用户角色与核心场景

| 角色 | 诉求 | 核心场景 |
|---|---|---|
| 终端开发者 | 非 AgentTarmac 发起的会话也能提醒 | A 审批 / B 澄清 / C 结束 |
| 手机操作者 | 收到提醒、点开即操作 | 放行、回答澄清、查看结果 |
| 本机配置者 | 手动登记本机其他 Agent | 在设置页添加/启用/停用/删除配置 |

### 4.3 按点击路线组织的功能流程（关键页面 + 步骤 + 反馈）

**路线 A · 配置接入（设置页）**
1. 入口：侧栏「设置」→ 自动 `refreshAgentConfigs()`。
2. 浏览：三个面板（本地 Agent 接入 / Top 7 名单 / 添加配置）；名单行含「添加配置」按钮（O6），预填官方 kind/命令。
3. 填写：选 attachMode → 表单按模式显示字段（O5）；hook 模式显示"仅审批可感知"提示。
4. 提交：成功 toast「配置已添加」+ 列表刷新；失败在 `#cfgError` 显示具体文案（kind 空/重复/attachMode 非法）。
5. 反馈：启用/停用/删除均有 toast + 列表刷新；设置页显示连接状态（未连接/已连接，读 `/api/agents`，O1）。

**路线 B · 澄清（手机）**
1. 事件：会话 `awaiting_input` 或 hook `Notification` → 卡片 + 手机 heads-up「需要澄清」（正文为问题摘要，≤120 字）。
2. 点击：直达放行台澄清卡片；若卡片不在列表，提示"该澄清请求已不在列表中"并可一键回历史（O4）。
3. 操作：填回答 → 提交 → 成功显示"回答已提交"或准确降级文案（O2）；失败 toast 具体原因。
4. 异常：daemon 重启后回答只记录、不伪造送达。

**路线 C · 会话结束（手机）**
1. 事件：终态 `completed/failed/closed` 三类均触发；`session_end` 帧与 `session/update` 终态均可消费（O3）。
2. 通知：手机 heads-up「会话结束 · 状态」，正文为截断摘要（O7）。
3. 点击：直达会话详情，只读查看，不推动执行。

**路线 D · 审批（复用，不变）**：手机「待放行」→ 放行台 → 放行/拒绝 → 回传；异常按 §4.3 提示。

### 4.4 每个优化点的详细说明与验收标准

| # | 详细说明 | 验收标准 |
|---|---|---|
| O1 | 配置 CRUD 不调用 `Bridge.Register`；设置页改为显示"登记/连接状态"两列，PRD 与 UI 文案统一为"启用=允许事件进入提示链路" | ① 新增配置后 `GET /api/agent-configs` 出现该行；② 未启动 connector 时设置页显示"未连接"，`GET /api/agents` 不含该 kind；③ 启动 `agenthub-connect -agent-kind <kind> …` 后显示"已连接"；④ UI/文档无"启用即注册"表述 |
| O2 | 澄清发布时注册 waiter（若 agent 支持回答回传），`delivered` 反映真实通道；否则 UI 文案固定为"已记录，等待 agent 侧支持" | ① 在线且 waiter 存在时提交回答返回 `delivered=true` 且卡片显示"回答已提交"；② 无 waiter 时返回 `delivered=false` 且不显示"原进程已断开"（改为准确降级文案）；③ 生产代码有 `RegisterClarificationWaiter` 调用点 |
| O3 | `notifySessionEnd` 判断改用原始 `p.status`；`wsToEvent` 增加 `m.type === "session_end"` 映射 | ① 构造 `completed/failed/closed` 各一次，手机均收到 1 条通知；② hook `SessionEnd` 上报也触发；③ `session_end` 帧在事件流可见；④ 不重复通知（去重键为 sessionId+status） |
| O4 | 历史回放时从 `clarification_request` 事件重建 `S.clarifications` | ① 手机重连后点旧澄清通知仍能定位卡片；② 卡片不存在时提示明确且可返回；③ 回放不重复弹通知 |
| O5 | attachMode 切换条件显示字段；hook 模式提示"仅审批可感知" | ① 选 `acp-connector` 显示 connectCommand、隐藏 hookEvent；② 选 `hook` 反之并显示提示；③ 保存后 status 与模式一致（hook=unverified） |
| O6 | roster 行「添加配置」按钮预填官方 kind/命令 | ① 点 Kilo Code 行预填 `kilo_code` + `agenthub-connect -agent-kind kilo_code kilo acp`；② 点 pi/Strix 行提示"待确认，暂不提供官方接入命令"；③ 提交后配置表新增该行 |
| O7 | 服务端对 `session_end` 的 summary 做 `snippet(120)` 截断 | ① agent 输出 >120 字时通知正文 ≤120 字；② 正文不含命令全文/参数 |
| O8（可选） | Android 按事件类型拆通知渠道 | 系统设置可分别开关审批/澄清/结束通知 |
| O9（可选） | 收敛 `agentConfigError` 到后端实际 3 种错误码 | 三类错误文案一致，无冗余别名分支 |
| N1（新增需求） | pi/Strix 官方 rpc/MCP 桥接评估 | 评审通过后方可进入实现；未通过前保持"待确认/未接入"，不引入第三方 adapter |

### 4.5 功能边界与不做的范围

- 只做"提示 + 手机操作推动执行"主线；三类事件之外不扩展。
- 配置接入只登记"事件如何进来"，不启动/停止进程、不自动发现、不存凭据与输出。
- 澄清不做 agent 侧协议扩展；回答送达能力受 agent 侧支持限制，不伪造。
- 会话结束只读提醒，不推动执行、不做会话治理。
- 审批沿用现有 fail-closed 与 10min 超时；daemon 重启缺口按 §4.3 只提示不修复。
- Top 7 名单是优先级口径，不是可注册项；pi/Strix 官方路径评估属新增需求（N1）。

### 4.6 优先级与迭代建议

- **迭代 1（P0，阻断核心承诺）**：O1（登记≠接入，状态诚实）、O2（澄清 delivered 真实化）、O3（终态通知全覆盖）。三项均为小改动、高收益，建议同一批次提交并补测试。
- **迭代 2（P1，体验与一致性）**：O4（卡片回放重建）、O5（表单联动）、O6（名单预填）、O7（通知正文截断）。
- **迭代 3（P2，可选）**：O8（通知渠道拆分）、O9（错误码收敛）。
- **单独评审（新增）**：N1（pi/Strix 官方路径），决定后才决定是否排期；不通过则 80% 目标缺口在文档中保持透明。
- **收尾**：回填 `docs/decision-log.tsv` 与 `docs/solution-design-external-session-governance.md` §6 的验证证据；运行 `go test ./...` 与 Android 构建；真机走查路线 A/B/C 全绿后提交。

---

## 附：待确认（承接 v0.4 §8，本次新增/收紧）

- `awaiting_input` 是否真由 agent"提问"时发出（决定澄清路径一/二）。
- 澄清回答的回传键：`clr_<hash>` 与 agent 原始 requestId 是否一致（O2 的前置）。
- Codex 状态事件（Notification/SessionEnd）能否上报（D5 决策里 Codex 待确认）。
- `RegisterClarificationWaiter` 应由哪个生产组件调用（connector 回传路径 or daemon 自身）。
- WS replay 窗口大小，决定 daemon 重启后 `notified` 内存去重表丢失是否导致重复通知。
