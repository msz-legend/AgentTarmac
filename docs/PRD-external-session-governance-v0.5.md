# PRD · 全 Agent 会话事件提示与手机操作闭环（优化版 v0.5.1）

- 版本：v0.5.1（v0.5 走查优化已实现于 `d5637a5`，并完成 2026-12-22 晚荣耀真机验收修订；文末附验收回填与残余项）
- 日期：2026-12-22
- 基线：`docs/archive/PRD-external-session-governance-v0.4.md` v0.4 → v0.5 基于 `958fe4c` + 走查时未提交改动；v0.5.1 基于实现提交 `d5637a5` + 真机验收修复提交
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
| O2 | **P0** | 必须修改 | B-4 | 澄清回答 delivered 与真实能力不符：当前 waiter 生产代码未注册，却可能记录 delivered=true；改成按 waiter 是否存在如实标记，无 waiter 时明确降级文案；因为伪造送达是不可接受的 |
| O3 | **P0** | 必须修改 | C-1~3 | 会话结束通知 completed/closed 不触发：当前用折叠后的 `p.state` 判断且 `session_end` 帧未映射，改成用原始 `p.status` 判断 + `wsToEvent` 新增 `session_end` 分支；因为三类终态都要覆盖 |
| O4 | P1 | 必须修改 | B-3 / E | 澄清卡片重启后丢失、且会话已结束的旧卡会残留：当前只存内存、历史回放不重建也不校验会话状态，改成重启从历史未解决事件重建，回放/实时只保留仍 `awaiting_input` 会话的未答卡；因为通知、卡片与会话状态必须一致 |
| O5 | P1 | 必须修改 | A-2 | 配置表单字段不联动：当前 attachMode 切换不隐藏无关字段、hook 无"仅审批"提示，改成条件显示+说明；因为避免错误预期 |
| O6 | P1 | 必须修改 | A-2 | 名单与配置表割裂：当前 roster 只读、已打通项仍需手填，改成名单行「添加配置」预填官方 kind/命令；因为落实"优先支持"意图 |
| O7 | P1 | 必须修改 | C-4 | 会话结束通知正文含输出全文：当前直接传 `p.content`，改成服务端 summary `snippet(120)`，并在手机通知边界按码点再截断（120+`…`，覆盖 `frame.out` 全量输出旁路）；因为 §6.1 不泄露输出 |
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
5. 反馈：启用/停用/删除均有 toast + 列表刷新；Android 上删除/提示使用系统原生对话框（WebView 不执行 `window.confirm` 时必须有可见反馈）。设置页每行显示连接状态（未连接/已连接，来自 `/api/agent-configs` 响应内 `connected` 字段：connector 在线计数或 hook 15 分钟内上报，O1）。

**路线 B · 澄清（手机）**
1. 事件：会话 `awaiting_input` 或 hook `Notification` → 卡片 + 手机 heads-up「需要澄清」（正文为问题摘要，≤120 字）。
2. 点击：直达放行台澄清卡片；若卡片不在列表，提示"该澄清请求已不在列表中"并可一键回历史（O4）。
3. 操作：填回答 → 提交 → 有 waiter 时显示"回答已提交"；无 waiter 时显示"回答已记录，等待 agent 侧支持"（delivered=false，O2）；失败 toast 具体原因。
4. 回看：已答卡片保留为记录，但不再计入顶栏/底部"待放行"；未答澄清与待审批共用同一计数口径。

**路线 C · 会话结束（手机）**
1. 事件：终态 `completed/failed/closed` 三类均触发；`session_end` 帧与 `session/update` 终态均可消费（O3）。
2. 通知：手机 heads-up「会话结束 · 状态」，正文为截断摘要（O7）。
3. 点击：直达会话详情，只读查看，不推动执行。

**路线 D · 审批（复用，不变）**：手机「待放行」→ 放行台 → 放行/拒绝 → 回传；异常按 §4.3 提示。

**路线 E · 异常退出与回看（daemon 重启 / 会话直接结束 / 控制台升级）**
1. daemon 重启或手机重开：重新拉取事件历史，未解决且所属会话仍 `awaiting_input` 的澄清重建为待确认卡片，可继续提交（200，按真实 waiter 情况返回 `delivered`，O4）。
2. 会话未经回答即 `completed/failed/closed`，或恢复为 `running`：放行台移除该会话的未答卡、顶部"待放行"与底部徽标同步扣减；之后刷新也不复活（O4）。
3. 从结束通知点入：打开会话详情回看状态与完整输出；返回不残留旧澄清。
4. 未送达（R10，已修）：`delivered=false` 表示 agent 未实际收到回答。澄清卡显示"未送达"状态 pill；daemon 重启后未送达卡按 `clarification_resolved(delivered=false)` 事件重建；文案为"回答已记录，但未送达：请在原会话窗口跟进该任务"。会话状态机不变，重启后列表可能仍显示"疑似失联"，卡内状态即下一步指引。
5. 升级 daemon 自愈（R9，已修）：手机壳每次回到前台或页面加载完成时，经页面内 `fetch('/healthz')` 比对服务端版本与页面内嵌版本，不一致则重载一次（每进程最多 2 次），无需手工清缓存；WebView 入口禁用 HTTP 缓存。

### 4.4 每个优化点的详细说明与验收标准

| # | 详细说明 | 验收标准 |
|---|---|---|
| O1 | 配置 CRUD 不调用 `Bridge.Register`；设置页改为显示"登记/连接状态"两列，PRD 与 UI 文案统一为"启用=允许事件进入提示链路" | ① 新增配置后 `GET /api/agent-configs` 出现该行；② 未启动 connector 时设置页显示"未连接"，`GET /api/agents` 不含该 kind；③ 启动 `agenthub-connect -agent-kind <kind> …` 后显示"已连接"；④ UI/文档无"启用即注册"表述 |
| O2 | 不伪造送达：当前生产不注册 waiter；`ResolveAgentResponse` 仅在 `HasClarificationWaiter(requestId)` 为真时把 `delivered` 记为 true，否则 false。UI 按 `delivered` 分支："回答已提交" / "回答已记录，等待 agent 侧支持"；不使用"原进程已断开"的臆断文案 | ① 无 waiter 提交回答：HTTP 200、`delivered=false`、`clarification_resolved.delivered=false`、UI 显示降级文案（真机通过）；② 单测注册 waiter 后提交返回 `delivered=true`、UI 显示"回答已提交"（`TestEmitFrameClarificationAndSessionEnd` 通过）；③ 生产代码不得写死 `delivered=true`，且本版不声称已接通真实 agent 回传（待确认） |
| O3 | `notifySessionEnd` 判断改用原始 `p.status`；`wsToEvent` 增加 `m.type === "session_end"` 映射 | ① 构造 `completed/failed/closed` 各一次，手机均收到 1 条通知；② hook `SessionEnd` 上报也触发；③ `session_end` 帧在事件流可见；④ 不重复通知（去重键为 sessionId+status） |
| O4 | 两道防线：① `RehydrateClarifications` 在 daemon 启动时从最近 200 条 UI 事件解包 `payload`，对未 resolved 且会话仍 `awaiting_input` 的澄清请求重建 `S.clarifications`；② 回放与实时状态事件只保留仍 `awaiting_input` 会话的未答卡，会话进入终态或恢复输入时移除未答卡、清选择并 toast；已答卡保留记录但不计入待放行 | ① daemon 重启 + 手机重开后原待确认卡片仍在（同 requestId），提交返回 200 且 `delivered=false`（真机通过；`TestClarificationRehydratesAfterRestart`）；② 未答会话进入 `completed/failed/closed` 或恢复 `running` 后，放行台该卡消失、顶栏与徽标计数同步减一、刷新不复活（真机 `awaiting_input→completed` 与单测）；③ 已 resolved 的澄清重启后不回退为待答；④ 回放不重复弹通知；⑤ 点击指向已不存在澄清的通知时给出明确提示且可留在/返回放行台，不白屏 |
| O5 | attachMode 切换条件显示字段；hook 模式提示"仅审批可感知" | ① 选 `acp-connector` 显示 connectCommand、隐藏 hookEvent；② 选 `hook` 反之并显示提示；③ 保存后 status 与模式一致（hook=unverified） |
| O6 | roster 行「添加配置」按钮预填官方 kind/命令 | ① 点 Kilo Code 行预填 `kilo_code` + `agenthub-connect -agent-kind kilo_code kilo acp`；② 点 pi/Strix 行提示"待确认，暂不提供官方接入命令"；③ 提交后配置表新增该行 |
| O7 | 服务端对 `session_end` 的 summary 做 `snippet(120)` 截断（frame 与 hook 两路）；手机 `notifySessionEnd` 再按 Unicode 码点截断到 120 + `…`，因为 `frame.out` 的完整输出会先于 `session_end` 到达通知边界。会话详情仍可看完整输出 | ① agent 输出 219 码点、尾标记 `TAIL_SHOULD_NOT_APPEAR_003` 时，Android 通知正文为 121 个 text 元素（120 码点 + `…`）、不含尾标记（真机 `dumpsys` 通过）；② 服务端 `session_end` summary ≤120 rune（`TestSessionEndSummaryTruncated`）；③ 点开详情仍能回看完整输出（真机通过）；④ 通知正文不含命令全文/参数 |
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
- **实测修订（v0.5.1，P0/P1 修复随验收一并落地）**：真机走查又发现 8 处实现缺陷（中文模式说明空白、Android 删除确认框不出现、pending 名单提示不可见、待放行计数漏澄清、通知边界未截断全量输出、无 waiter 仍记 delivered=true、重启后回答 404、会话结束后旧澄清卡残留），均已修复并复验；详见 `docs/solution-design-external-session-governance.md` §8.1 R1–R8。验收证据回填 §6/§8.1。
- **已修（原 P1，R9）**：升级 daemon 后荣耀 WebView 旧控制台 JS——已上线三层自愈（WebView `LOAD_NO_CACHE` + `/healthz` 版本比对 + 前台/页面完成时自动重载，每进程限 2 次）；真机升级/回退双向命中并收敛。
- **已修（原 P2，R10）**：`delivered=false` 的"未送达"状态 pill、重启后重建未送达卡与跟进文案已上线（338a144）。留待产品确认仅剩：通知点入时"已加载历史事件"toast 重复一次的表面噪音。

---

## 附：待确认（承接 v0.4 §8，本次新增/收紧）

- `awaiting_input` 是否真由 agent"提问"时发出（决定澄清路径一/二）。
- 澄清回答的回传键：`clr_<hash>` 与 agent 原始 requestId 是否一致（O2 的前置）。
- Codex 状态事件（Notification/SessionEnd）能否上报（D5 决策里 Codex 待确认）。
- 真实回答回传通道是否接入、由哪个生产组件注册 waiter（connector 回传路径或 daemon 自身）；未接入前 O2 固定按 `delivered=false` 降级，不声称送达。
- R9（已解决，P1 关闭）：荣耀 WebView 缓存旧 JS 的精确根因未再深究，但三层自愈（`LOAD_NO_CACHE` + `/healthz` 版本比对 + 自动重载）已在真机验证升级/回退双向收敛，无需手工清缓存。
- R10（已解决，P2 关闭）：`delivered=false` 已有"未送达"状态、重建与文案（338a144）；"未送达"不再升级为独立会话级状态，卡内指引已足够。
- 真机验收使用注入的 ACP 事件（本机构造 args）；真实 Claude Code/Codex 等 Agent 的澄清与终态端到端、O3 `failed/closed`/hook `SessionEnd` 真机路径未逐项验证。
- WS replay 窗口大小，决定 daemon 重启后 `notified` 内存去重表丢失是否导致重复通知。
