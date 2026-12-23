# Solution Design · 全 Agent 会话事件提示与手机操作闭环

- 日期：2026-12-22
- 基线：`HEAD`（工作区无跟踪改动，PRD v0.4 已落盘，现归档于 `docs/archive/PRD-external-session-governance-v0.4.md`）
- 目标：按 `docs/archive/PRD-external-session-governance-v0.4.md` v0.4 实现（已被 v0.5.1 取代）
- 流程：vibe-dev-pipeline（Gate1 边界卡片 → Gate2 本文档 → Build → Gate3 冻结 → Self-test → Verify）
- 状态：**v1（切片 A/B/C 已实现；本轮追加 PRD v0.5 走查优化 O1-O7，见 §8）**

---

## 1. Gate-1 已确认边界

- 范围：PRD §3.5 配置接入（新增）+ §3.3 澄清（新增最小闭环）+ §3.4 会话结束手机提醒 + §3.6 名单展示；§1.3 非目标全部保留，不做会话治理/进程接管/continue/terminal/agent 侧 ask_user 协议。
- 当前事实基础：已接入 4 类（claude_code/codex/opencode/hermes）+ 本轮已打通的 `kilo_code`/`deepseek_harness`（`acp_kinds.go:20-26`）；pi/Strix 标"待确认"，不引入第三方 adapter。
- 角色隔离：③ Build = lead 实例；④ Self-test = 委派另一模型实例（agent_route），report-only；⑤ Verify = 手点 P0 + click-test。

## 2. Gate-1 卡片决策（6 条，全部 confirmed）

| # | 事项 | 决策 | 依据 |
|---|---|---|---|
| D1 | §8-5 双通道 | 并存各管各终端（Web Push + 手机 Bridge heads-up，不重复提醒） | 用户卡片 |
| D2 | §8-6 unverified | 允许保存并标记 `status=unverified` | 用户卡片，对齐 PRD §3.5.3 |
| D3 | §8-8 hook 覆盖 | 新增：为 hook 增加状态上报（Claude Code 官方事件；Codex 待确认） | 用户卡片 |
| D4 | §8-9 桌面壳常驻 | 不纳入，用户自行保持在线 | 用户卡片 |
| D5 | hook 事件范围 | Claude Code 用官方 `Notification(agent_needs_input/idle_prompt)` → 澄清、`SessionEnd` → 结束；Codex 标待确认 | 用户卡片 + 官方 Hooks 文档 |
| D6 | hook 回传通道 | 复用 `POST /api/hook/intake` 扩展 `eventType`，不改新端点 | 用户卡片，`server.go:798` |

## 3. 总体技术决策

| # | 决策 | 内容 | 依据 |
|---|---|---|---|
| T1 | 配置持久化 | `registeredMigrations` 追加 `0011_agent_configs`：`CREATE TABLE agent_configs(kind TEXT PRIMARY KEY, display_name TEXT, attach_mode TEXT, enabled INTEGER, connect_command TEXT, hook_event TEXT, status TEXT, created_at INTEGER, updated_at INTEGER)` | `db_init.go:22-113` 现有 0001-0010 有序表 |
| T2 | 配置→注册 | 新增 `AgentConfigManager` 持有 `*acpclient.Store` + `*bridge.Bridge`；启用时按 `attachMode=acp-connector` 的 `kind` 注册 `BaseAdapter`（`Bridge.Register` 任意非空 kind，`bridge.go:408-421`）；hook 方式仅登记，不注册 adapter | `bridge.go:407-421` |
| T3 | 配置 CRUD 接口 | `GET/POST /api/agent-configs`、`PUT /api/agent-configs/{kind}`、`DELETE /api/agent-configs/{kind}`，全部 `s.auth`（写操作加 `s.idempotent`）；kind 空/重复/attachMode 非法返回 400 + `code` | `server.go:320-360` 路由风格 |
| T4 | 三类事件规范化 | 不改提示链路按 kind 分支；新增 `clarification_request` 走 `bridge.broadcast` + `recordUIEvent`，复用 `ResolveAgentResponse` 语义（agent.response 广播 + finished 事件），`session/update` 终态新增服务端推送 | `bridge.go:649`、PRD §3.3-3.4 |
| T5 | 澄清回传 | `POST /api/clarifications/{id}/answer` → `ResolveAgentResponse` 同构（pending waiter 或 connector 回传），无通道时同样提示"已记录但未送达" | PRD §4.2/§4.3 |
| T6 | 手机通知扩展 | `ApprovalNotifier` 扩展支持 notification type（approval/clarification/session_end），`AgentHubBridge` 新增 `notifyClarification`/`notifySessionEnd`；点击路由复用 `EXTRA_OPEN_DESK` + 新增 `EXTRA_NOTIFICATION_TYPE` 直达卡片 | `AgentHubBridge.java:11,50`、`ApprovalNotifier.java:19-85` |
| T7 | hook 状态上报 | `cmd/hub-hook/install.go` 注册 Claude Code `Notification`（matcher `agent_needs_input`/`idle_prompt`）→ 澄清、`SessionEnd` → 结束；`POST /api/hook/intake` 增 `eventType` 字段（`tool_call`/`clarification`/`session_end`），`canonicalHookSessionID` 复用；Codex 标待确认 | `server.go:798-876`、`install.go:16-35` |
| T8 | 设置页入口 | `view-settings`（`index.html:598-686`）新增"本地 Agent 接入"分区 + 名单展示（§3.6.1 表格），不新建页面 | PRD §3.5.2 |
| T9 | Verify 口径 | 验收 #3 澄清按 §7.1 降级：路径一抓 `awaiting_input` 真实帧，无法确认则"设计评审通过 + 前置条件登记"；#6 推动执行仅在线场景验证 | PRD §7.1 |

## 4. 阶段计划与交付物

| 阶段 | 内容 | 交付物 | 门禁 |
|---|---|---|---|
| A | 迁移 0011 + Store 配置方法 + CRUD API + 设置页分区/名单展示 | go test 绿 + 切片提交 | `GET /api/agent-configs` 可见预置名单 |
| B | 三类事件手机推送：澄清事件（session/update + hook notification）+ 终态推送 + Bridge 通知扩展 + 点击路由 | go test 绿 + 切片提交 | 手机收到三类 heads-up |
| C | 澄清回答回传 + hook 状态上报（新增）+ 判决缺口提示 | go test 绿 + 切片提交 | 在线回答推动会话继续 |
| Gate3 | 冻结范围文档 + 回填 §6 | docs 更新 | 无新增需求混入 |
| Self-test | 独立模型实例审查 diff | 报告 | report-only |
| Verify | 逐条核对 PRD §7 验收 8 条 | 证据回填 §6 | 按口径全部通过或明确待确认 |

提交策略：A/B/C 各 ≥1 原子提交（git-workflow-and-versioning）。

## 5. 风险与回退

| 风险 | 概率 | 缓解/回退 |
|---|---|---|
| Claude Code Notification hook 事件未在本机触发 | 中 | 按 §7.1 降级验收（设计评审 + 前置条件登记）；不伪造事件 |
| 配置表迁移对旧库不兼容 | 低 | 仅 CREATE TABLE IF NOT EXISTS，migrations 表幂等 |
| 新增 Web Push 与手机 Bridge 重复提醒 | 低 | D1 并存各管终端，Web Push 面向 PC，手机仅 Bridge |
| 会话状态终态推送需区分已处理 | 中 | 服务端按 status 去重 + 手机按 sessionId+status 去重 |
| index.html 单文件改动回归面大 | 中 | 每条独立 commit + `go test ./...` + node --check 内联 JS |

## 6. 证据回填区（Build 填写；Verify 补实测）

Build（2026-12-22，S1-S3 + O1 连接性重构，HEAD 基线 00be644）：

- A：登记/连接闭环——`GET/POST/DELETE /api/agent-configs`（console.go，迁移 0011 agent_configs 表）；roster 静态表带 connectHint；`agenthub-connect role=connector&kind=` WS 拨入携带身份参数（connector.go:593）；`connected` 实时判定（bridge.go KindConnected = connector 在线计数 ∪ hookSeen 15min TTL），liveness_test.go 全链路断言（dial→true→close→false→hook 衰减）通过。内置 kind 不再恒"已连接"（smoke 实测 AgentKinds() 为静态注册表，据此重构，见 decision-log T17）。
- B：澄清与终态——`session_end` 事件按原始 status 透传（index.html wsToEvent + notifySessionEnd 判定改 payload.status，O3/T10）；summary 服务端 120 rune 截断（server.go contentSnippet，O7/T11，frame/hook 双路径单测 TestSessionEndSummaryTruncated）；回放重建澄清卡片（loadEventHistory 收集 clarification_resolved→未 resolved 重建 S.clarifications，O4/T14）；表单按 attachMode 联动（O5/T15）；roster「添加配置」预填、pending 项禁用（O6/T16）；澄清降级文案诚实化（O2/T12，"回答已记录，等待 agent 侧支持"）。
- C：Android 通知链（ApprovalNotifier/MainActivity/AgentHubBridge）经 1de82f3/ffb29c1 已入主线；本轮新增事件在 WebView 内复用既有 desk 渲染。真机走查后补一处原生改动：`MainActivity` 注册 `WebChromeClient` 的 `onJsConfirm/onJsAlert`（WebView 默认吞掉 `window.confirm/alert`，删除配置确认框在手机上完全不出现）；assembleDebug 通过。
- Verify（2026-12-22 20:55–21:25，荣耀 YXDBB20902201027 + Windows daemon `127.0.0.1:18911` + `adb reverse`，`/acp/frame` 注入 ACP 事件构造场景）：**A/B/C/E 核心路径实测通过**。O1 用 `smoke_agent` connector 拨入后配置行变"已连接"、断开后变"未连接"；O2 提交回答返回 `delivered=false`，事件与 UI 都按"已记录，等待 agent 侧支持"呈现；O3 `completed` 真机到达 1 条通知，点通知落到会话详情并显示 full output；O4 daemon 重启后待确认卡片仍在且可提交，会话终态/恢复输入时卡片实时收起；O5/O6 模式联动、预填、待确认提示见 §8.1；O7 Android 通知正文 121 码点。证据为真机截图、`dumpsys notification` 与接口响应（验收临时文件未入库，数值记录于此）。
- Verify 未覆盖：O3 的 `failed`/`closed`/hook `SessionEnd` 仅单测覆盖，未逐项真机复测；O2 `delivered=true` 路径因生产无 waiter 按 G2 不可达（不伪造）；未接真实第三方 Agent 做端到端（注入 args 均为本机构造）。残余问题与上线风险见 §8.1。

## 7. 明确不做（对齐 PRD §1.3）

- 不做会话治理/批量操作/导出改造。
- 不做进程接管/启动/停止托管。
- 不做 continue/terminal 控制。
- 不实现 agent 侧 `ask_user`/`elicit` 协议扩展。
- 不改 daemon 网络绑定与授权模型。
- 不引入第三方开源 adapter（pi-acp 等）；pi/Strix 保持"待确认/未接入"。

---

## 8. 优化轮 Gate-2 补充（PRD v0.5 走查 · O1-O7，2026-12-22）

Gate-1 卡片决策（4 条，全 confirmed，m06879）：

| # | 事项 | 决策 | 依据 |
|---|---|---|---|
| G1 | 范围 | P0+P1 七条（O1-O7）；O8/O9（P2）与 N1（新增）不做 | 用户卡片 |
| G2 | O2 delivered | 诚实降级文案：不注册 waiter，`delivered=false`，文案改"已记录，等待 agent 侧支持"，绝不伪造送达 | 用户卡片 + `RegisterClarificationWaiter` 生产零调用事实 |
| G3 | O1 启用语义 | 只修状态展示：不注册 adapter；设置页显示登记/连接两态（连接态读 `/api/agents`），文案统一"启用=允许事件进入提示链路" | 用户卡片 + `Bridge has no Remove` 注释事实 |
| G4 | 真机验证 | 荣耀真机 A/B/C 三条路线全走，用事件注入构造澄清/终态场景 | 用户卡片 |

技术决策（每条含被否方案）：

| # | 决策 | 内容 | 被否方案与原因 |
|---|---|---|---|
| T10 (O3) | 终态判定改原始 status | `notifySessionEnd` 判定改用 `payload.status`（原始 ACP/hook status，映射前）；`wsToEvent` 增加 `type==="session_end"` 分支透传为 status 事件（带 `isComplete`）；Web Push/手机去重键仍为 sessionId+status | 改 `mapState` 保留原始值会波及队列渲染等所有消费方，面大；单点修 `notifySessionEnd` + 新增映射最小 |
| T11 (O7) | 服务端截断 summary | `PublishSessionEnd` 入参 summary 在 `server.go` EmitFrame 处以 `snippet(text,120)` 截断（复用既有 helper），hook 路径同样截断 | Android 端截断会让通知与 Web 事件流不一致，且泄露面在服务端先收敛 |
| T12 (O2) | 澄清文案诚实化 | `submitClarification` 依 `delivered` 分支：true→"回答已提交"；false→"回答已记录，等待 agent 侧支持"；不再出现"原进程已断开"臆断文案。不改后端 delivered 语义 | 注册 waiter（G2 否决：伪造送达）；真实回传闭环（G2 否决：clr_ 键一致性未确认） |
| T13 (O1) | 登记/连接两态 | `GET /api/agent-configs` 响应增 `connected` 布尔（服务端用既有 agents 注册表判定 kind 是否在线），设置页列表新增"连接"列：已连接/未连接；文案"启用=允许事件进入提示链路"；配置面板说明"删除仅移除登记，已运行 connector 需自行停止" | 前端自行 fetch `/api/agents` 合并（否决：两次请求时序不一致，状态可能互相矛盾） |
| T14 (O4) | 回放重建澄清卡片 | `loadEventHistory` 渲染历史 `clarification_request` 事件时重建 `S.clarifications`（去重 by requestId，置 replay 时不弹通知） | 持久化澄清表（否决：超本轮边界，daemon 重启场景留待确认清单） |
| T15 (O5) | 表单按模式联动 | attachMode=acp-connector 显示 connectCommand、隐藏 hookEvent；=hook 显示 hookEvent、隐藏 connectCommand 并提示"仅审批可感知"；必填校验跟随模式 | 保持平铺+说明文字（否决：用户实测仍会填错） |
| T16 (O6) | 名单行预填 | roster 行加「添加配置」按钮：verified 项预填官方 kind/attachMode/connectCommand；pending 项（pi/Strix）按钮禁用并提示"待确认，暂不提供官方接入命令"；roster 数据源仍在 `console.go:192-201` 静态表，增 connectHint 字段 | 名单做成可注册项（否决：违反 PRD §4.5"名单不是可注册项"） |

数据形状（一次定义，后续引用）：`/api/agent-configs` 响应 `{configs:[{kind,displayName,attachMode,enabled,connectCommand,hookEvent,status,createdAt,updatedAt,connected:bool}],roster:[{kind,label,share,note,status,connectHint?}]}`；`session_end` 事件 payload `{sessionId,status,agentKind,summary≤120}`。

切片计划（每片独立提交，go test + node --check 门禁）：

| 切片 | 内容 | 门禁 |
|---|---|---|
| S1 | O3+O7：终态判定原始 status + `session_end` 映射 + 服务端 summary 截断（Go+Web） | 新增单测（三终态各一）+ go test 全绿 |
| S2 | O2+O1：澄清文案诚实化（Web）+ agent-configs `connected` 字段（Go+Web） | go test 全绿 + node --check |
| S3 | O4+O5+O6：回放重建卡片 + 表单联动 + 名单预填（Web+roster Go） | go test 全绿 + node --check |
| Gate3 | 冻结 + 文档回填 | 无新需求混入 |
| Self-test | 异模型审查（agent_route 选型，report-only） | 报告问题清单 |
| Verify | 荣耀真机 A/B/C 逐条验收（§4.4 表） | 证据回填 §6 |

假设与待确认（承接 PRD 附录）：`clr_<hash>` 回传键一致性、Codex 状态事件、WS replay 窗口 —— 均不阻塞本轮（G2 已按降级口径实现）。

### 8.1 真机走查发现与修订（验收实测，2026-12-22）

| # | 走查发现（当前 → 问题） | 修订 / 结论 | 证据与状态 |
|---|---|---|---|
| R1 | 设置 → 添加配置 → 选 `acp-connector`：模式说明整行空白；中文源码里该 div 的初始文本为空，i18n 扫描把它当默认文本 | 初始文本放回中文说明；新增 `qa/scripts/i18n-empty-scan.py` 门禁（`empty-data-i18n: 0`） | 真机截图 + 扫描通过；已修 |
| R2 | 设置 → 删除配置：手机点"删除"没有任何反应，桌面则弹 `confirm` | `MainActivity` 注册 `WebChromeClient`，`onJsConfirm/onJsAlert` 用原生 AlertDialog；取消/确认分别验证 | 真机取消保留、确认删除；已修 |
| R3 | 设置 → 名单 pending 行（pi/Strix）：按钮禁用后无任何提示，触屏看不到 title | 改为可点击并 toast"待确认，暂不提供官方接入命令"，不预填、不提交 | 真机 toast 可见；已修 |
| R4 | 顶栏/底部"待放行"只看 `S.pending`，放行台里的未答澄清不计入，出现"有卡片可答但徽标 0" | `pendingActionCount = pending approvals + unanswered clarifications`，顶栏、底部徽标、状态卡统一使用 | 真机 0↔1 随澄清出现/提交变化；已修 |
| R5 | O7 通知：`frame.out` 的状态事件带全量输出，先于截断后的 `session_end` 到达手机，通知正文仍可能很长 | 通知边界再截一次：按码点 120 + `…`；列表仍用服务端截断摘要 | `dumpsys` 121 个 text 元素、以 `…` 结尾、无尾部标记；已修并复验 |
| R6 | O2 提交回答后 `clarification_resolved` 记录 `delivered=true`，实际没有 waiter 送达 | `ResolveAgentResponse` 仅当存在 waiter 才写 `delivered=true`；无 waiter 写 `false`，UI 显示"回答已记录，等待 agent 侧支持" | 真机事件 `delivered=false`、UI 与之一致；已修 |
| R7 | daemon 重启后待确认卡片消失；且重启前已显示过的卡片再提交会 404 | `RehydrateClarifications` 从最近 200 条 UI 事件中解包 `payload` 重建，限定未 resolved 且会话仍 `awaiting_input`；`NewServer` 时执行 | 真机重启后卡片仍在、提交 200 `delivered=false`；`TestClarificationRehydratesAfterRestart`；已修 |
| R8 | O4 残留：会话未答而直接进入终态时，已答/未答的旧澄清卡仍留在放行台；刷新可能把旧 `clarification_request` 重新灌回 | 回放只保留会话 `rawStatus=awaiting_input` 的澄清；实时状态事件若不再是 `awaiting_input` 则移除未答卡、清选择并 toast | 真机 `awaiting_input→completed` 后待放行 1→0（截图 l1/l2）；单测；已修 |
| R9 | **升级 daemon 后手机仍执行旧控制台 JS**：服务端响应已是 `Cache-Control: no-store` 且含新代码，荣耀 WebView 仍用旧脚本，导致 R8 修复在真机"看起来没生效" | 三层防御：① WebView `LOAD_NO_CACHE`（入口文档永不走本地缓存）；② `/healthz` 返回 `version`（服务端构建版本）；③ 手机壳每次 `onResume`/`onPageFinished` 在页面内 fetch `/healthz` 比对 DOM 版本戳（`__TARMAC_BOOT__.version`），不一致则重载一次，每进程最多 2 次自愈（防循环） | 真机完整周期（荣耀 YXDBB20902201027）：升级 daemon 后 probe 命中 `console version changed v0.2.0-m2 -> v0.2.0-m2-hotfix; reload once to drop stale cache` → `confirmed fresh after heal`；反向降级同样命中。**已修并复验（P1 关闭）** |
| R10 | `delivered=false` 后会话仍是 `awaiting_input`；daemon 重启后该会话在"会话"页显示红色"疑似失联"、继续/分叉禁用，顶栏却是"待放行 0" | 不改会话状态机，改诚实展示：澄清卡生命周期 pill（待确认/已回答/未送达）；重启后从 `clarification_resolved(delivered=false)` 事件重建"未送达"卡（不受 `awaiting_input` 过滤限制）；文案改为"回答已记录，但未送达：请在原会话窗口跟进该任务" | commit 338a144；`TestClarificationRehydratesAfterRestart` 断言重建卡含 `delivered=false` 与 answer；go test 全绿；**已修（P2 关闭）** |

走查观察（不阻塞验收，未修）：从通知点入详情时 "已加载历史事件" toast 出现两次（WebView 重进时初始化被触发两次，根因待确认）。
