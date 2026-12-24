# AgentTarmac 放行台 · 控制台体验优化 PRD

- 版本：v0.1（优化提案）
- 依据代码：`D:\DevTools\AgentHub`，HEAD `b41449f`（工作区未跟踪：`qa/e2e/`、本文件）
- 覆盖对象：`internal/server/web/index.html`（单文件控制台，2975 行）、`internal/server/console.go`、`internal/server/console_auth.go`、`internal/server/server.go`、`internal/acpclient/*`
- 结论口径：**只描述代码与文档可验证的行为**；无法从代码确认的写成「待确认」，不臆测

---

## 0. 背景与目标（一页速览）

**背景**：AgentTarmac 的控制台已经能跑通「看到待批 → 判决 → 派发 → 回看」主链路，但它是**单人本机、长时间挂着、多标签并用**的工具，而当前实现是按「一次会话、一个标签、刚启动」的假设写的：令牌只活在一个标签的 `sessionStorage` 里、事件流只渲染最近 300 条、动作可用性由前端猜、失败只有一句 toast。随着规则表与任务台账开始承担真实工作（放行策略、任务调度），这些「能用但不可信」的细节开始产生实际代价：**判决可能基于截断信息、复盘可能看不到全量、恢复可能无路可走**。

**目标**：不新增业务能力，把已有功能做到「判决可信、数据自证、会话可续、动作不撒谎」（详见 §1.6 的 G1–G4 与成功指标）。

**范围**：10 条优化（P0×3 / P1×5 / P2×2），全部绑定到具体点击路径与代码位置；5 条识别出的能力缺口标为「新增」并排除在本次交付之外（§6.1）。

**不在范围**：webhook 配置界面、多用户与权限、移动端、服务端全量导出、fork 运行时改造、Agent 在线态检测。

---

## 1. 现状说明（后续所有判断的依据）

### 1.1 产品定位

AgentTarmac 是「本机多 Agent 审批与调度控制台」：daemon 通过 ACP 驱动 claude_code / codex / dsh / gemini_cli / opencode / cursor 等 CLI，把所有需要人类拍板的工具调用收敛到一个浏览器页面（放行台），并提供任务派发、会话回看、事件流、规则与审批记忆管理、内嵌终端、通知配置。

### 1.2 功能模块与边界

| 模块 | 视图 | 做什么 | 不做什么（代码事实） |
|---|---|---|---|
| 放行台 | `view-desk` `#queue` | 待批卡片、四条判决（放行一次/本会话/永久/拒绝）、键位 1–4 与 j/k、永久放行二次确认、拒绝需说明 | 不提供批量放行；不提供审批历史（在规则页） |
| 看板 | `view-board` | 4 个磁贴 + 活跃会话 + 待放行只读行 + 最近事件 | 看板行不可点、不可判决（`renderBoard`，index.html:1684） |
| 会话中心 | `view-sessions` | 会话列表、展开详情（任务描述 + 回话气泡 + 工具轨迹 + 事件尾）、继续/分叉/终端、导出 JSON/MD | 不做会话删除、不做全文检索、不加载更早事件 |
| 任务台账 | `view-tasks` | 派发表单（kind/cwd/prompt）、队列暂停/恢复、状态筛选、重试/取消/查看会话 | 不做任务编辑、不做优先级调整、不展示 token 成本 |
| 事件流 | `view-stream` | 类型/会话过滤、加载历史、CSV 导出 | 不做服务端全量导出、不做时间范围筛选 |
| 规则/记忆/审批 | `view-rules` | 三段列表、搜索与 scope 过滤、编辑弹窗、删除、CSV/JSON 导出 | 不做规则批量导入、删除无确认无撤销 |
| 内嵌终端 | `view-terminal` | xterm.js + `GET /api/sessions/{id}/terminal-ws` 附着 agent CLI | 不做多标签终端、不做重连、不做会话切换器 |
| 设置 | `view-settings` | 只读展示地址/令牌掩码/版本/保留期、语言、通知状态与测试 | **不能配置 webhook**（只能启动参数 `-feishu-webhook` / `-wecom-webhook`，console.go:256/285） |
| 登录 | `#authOverlay` | 一次性引导码换 8h 会话令牌（sessionStorage），刷新轮转 | 不做登出按钮（前端无 logout 入口）、不做多标签共享 |

### 1.3 页面与接口结构（关键路由，server.go:297–359）

- 认证：`POST /api/auth/session`（引导码→令牌，console_auth.go:89，首次成功即烧毁 `bootstrapHash`，:127）、`POST /api/auth/refresh`（轮转，:149）、`/api/auth/logout`（前端未调用）
- 读：`GET /api/events`、`/api/sessions`、`/api/agents`、`/api/tasks`、`/api/tool-calls?sessionId=`、`/api/permission-requests?outcome=`、`/api/approvals`、`/api/approval-memory`、`/api/rules`、`/api/notify/status`、`/api/fs/roots|list|recent`（server.go:349-352）
- 写：`POST /api/tasks`、`/api/tasks/{id}/retry|cancel`、`/api/tasks/queue/pause|resume`、`/api/sessions/{id}/fork|continue|terminal`、`/api/permission-requests/{id}/decision`（带 `idempotent` 中间件）、`PUT|DELETE /api/rules/{id}`、`PUT|DELETE /api/approval-memory/{id}`、`POST /api/notify/test`、`/api/push/subscribe`
- 实时：`WS /ws`（前端用 `?token=` 传令牌，index.html:1337）、`GET /api/sessions/{id}/terminal-ws`（console.go:443）

### 1.4 主要数据流

1. Agent CLI 产生权限请求 → daemon 落库 `permission_requests` + WS 推 `permission_request`（含 command/options/question/task_prompt/recent_messages）→ 前端入 `S.pending` → 判决 → `ResolvePermission` → 写规则/记忆 → WS 推 `permission.resolved`。
2. 派发任务 → `POST /api/tasks` → 队列 → `task.event` 驱动 `refreshTasks` → 会话行 → 继续/分叉/终端。
3. 事件：daemon 内存 ring + SQLite `ui_events` → `GET /api/events`（游标 `before`）→ 前端 `S.events`（上限 2000，onEvent slice）→ 时间线/看板/详情。
4. 浏览器会话：引导码 → 8h 令牌（24h 绝对上限）→ 每 ~7h55m 轮转一次 → 轮转即删旧 token（console_auth.go:162）。

### 1.5 现状判断摘要

控制台功能密度高、单文件实现，主链路（放行、派发、回看）可用；**问题集中在四处**：①「恢复态」数据不完整却仍可下判决（安全相关）；②列表/时间线的「已加载 vs 可见 vs 全量」三者不一致，且提示缺失；③多标签会话令牌互相踢下线、新标签无法登录；④动作可用性靠前端猜测（fork、终端、通知、状态枚举），失败时只有一句 toast。以下优化点均绑定到具体点击路径。

### 1.6 优化目标与成功指标

本 PRD 不改变产品定位与业务边界，只把「已存在的能力」做到可信、可恢复、可解释。四个目标按优先级排列：

| 目标 | 现状痛点 | 成功指标（可验收） |
|---|---|---|
| G1 判决可信 | 恢复态卡片用截断模式串冒充完整命令，且四按钮可点（P0-1） | 100% 的待批卡片在渲染前通过「字段完整性」判定；信息不完整时判决按钮数 = 0 |
| G2 数据自证 | 时间线只渲染 300 条、导出范围与屏幕不一致、磁贴口径不明（P0-2、P2-9） | 界面可见条数 = 导出条数 = 声明的「已载入 N 条」；每个计数文案都有唯一可验证定义 |
| G3 会话可续 | 新标签必卡登录、双标签互踢、轮转无宽限（P0-3） | 已登录前提下新标签接管成功率 100%；跨一次轮转周期 0 次 401 |
| G4 动作不撒谎 | fork 可点继续、终端文案与实现不符、通知谎报已开启、状态显示英文/错映射（P1-4~P1-8、P2-10） | 可点动作的后端成功率 = 100%（不可用的一律禁用并给出原因）；界面出现的状态词 100% 三语本地化 |

非目标（明确不做，理由见 §6）：不新增 webhook 配置界面、不做多用户与权限模型、不做移动端适配、不做服务端全量导出、不改 fork 的运行时语义。

---

## 2. 用户角色与核心场景

| 角色 | 目标 | 频率 | 关键路径 |
|---|---|---|---|
| 本机操作者（主要角色，单人） | 高危命令第一时间看到、判断、放行或拒绝 | 每天多次 | 打开页面 → 登录 → 放行台 → 判决 → 回看会话 |
| 任务派发者（同一人） | 把一句话需求丢给某个 CLI，盯住结果 | 每天数次 | 任务页 → 填 cwd/prompt → 派发 → 台账筛选 → 查看会话 |
| 审计者（同一人，事后） | 查「谁批了什么、为什么」 | 每周 | 规则/记忆/审批记录 → 搜索 → 导出 |
| 多标签使用者（同一人，常态） | 放行台开一个标签、任务页开一个标签 | 每天 | 新标签登录 / 旧标签保活 |

核心场景（本 PRD 的验收基线）：
S1 冷启动登录 → S2 放行一条高危命令 → S3 派发任务并跟踪 → S4 回看某次会话的回话与工具轨迹 → S5 复盘审批记录 → S6 断网/重启/关标签后的恢复 → S7 收到通知并点回目标对象。

---

## 3. 按点击路线组织的功能流程（现状 + 目标）

### 路线 A：冷启动登录（S1）

1. 打开 `http://127.0.0.1:<port>/` → 无 `sessionStorage.agenthub.token` → `showAuth()`（index.html:1242）→ 输入启动日志里的一次性引导码 → `POST /api/auth/session`。
2. 成功 → `storeSession` 写 TOKEN + sessionStorage → `initialLoad()`：并行拉 events/sessions/agents/rules → 合并 DB 中 pending → 再拉 tasks?（**否**，initialLoad 不请求 `/api/tasks`）→ `startConsole()` → 连 WS。
3. 目标：登录成功后落到**上次停留的视图**（见 P2-9），首屏 1s 内可见待批数量；失败态区分「码错误 / 已被使用 / 被限流 15 分钟」。

### 路线 B：处理一条待批请求（S2，主路径）

1. 侧栏「放行台」→ 卡片列表 → 点卡片或按 j/k 选中 → 读命令、风险、上下文（用户问题/任务描述/近期消息/选项）。
2. 按 1/2/3/4 或点四个按钮 → 永久放行需二次确认 → 成功后卡片消失、计数减一、其他标签同步。
3. 目标：卡片必须**信息自足**（完整命令、完整选项、来自哪个会话的哪一步）；恢复态卡片（daemon 重启后从 DB 合并）在信息不足时**只读**，不得凭残缺信息放行（P0-1）。

### 路线 C：派发任务并跟踪（S3）

1. 任务页 → cwd（默认带上次目录）→ prompt → 派发 → toast「任务已入队」→ 台账出现新行。
2. 切到筛选「排队中」→ 期望看到刚入队的任务（**现状为空**，P1-4）→ 等 running → finished 后看行内回话摘要 → 点「查看会话」跳会话详情。
3. 目标：状态筛选、药丸、行内摘要三者一致且三语；派发失败给出字段级错误（P2-10）。

### 路线 D：回看一次会话（S4）

1. 会话页 → 展开某会话 → 顶部任务描述 → 回话气泡 → 工具轨迹 → 最近事件 → 导出 JSON/MD。
2. 想往上翻更早的内容（**现状没有入口**，P1-5）→ 想看某次工具调用的完整入参（**现状只有 title 与 80 字符**）。
3. 目标：详情内可「加载更早」直到该会话起点，并有明确「已到起点」态。

### 路线 E：复盘审批（S5）

1. 规则页 → 搜索/scope 过滤 → 看规则、记忆、审批记录 → 编辑 → 删除（**现状点即删，无确认**，P1-8）→ 导出。
2. 目标：破坏性操作可撤销；审批记录能定位到会话。

### 路线 F：异常与恢复（S6）

1. daemon 重启 → 页面 WS 重连（退避 500ms×n，上限 8s）→ 待批从 DB 合并（上下文缺失，P0-1）。
2. 刷新页面 / 新开标签（Ctrl+L / 复制链接）→ **新标签无令牌且引导码已烧毁 → 卡在登录页**（P0-3）。
3. 两个标签都开着 → 先轮转者使另一个 401 → 被踢到登录页（P0-3）。
4. 目标：任一时刻至少一个标签保持登录；新标签自动接管；全无令牌时给出**可执行**的恢复指引（不是「重新登录」四个字）。

### 路线 G：通知（S7）

1. 设置 → 开启桌面通知 → 期望「后台推送已开启」只在 Service Worker 注册 + 订阅 + 服务端登记三步都成功时出现（**现状 catch 后仍报成功**，P1-7）。
2. 收到「任务完成」通知 → 点开 → 期望定位到该任务（**现状一律跳放行台**，P1-7）。

### 路线 H：终端（S3 分支）

1. 会话行 → 「在系统终端打开」→ 实际打开的是**内嵌 xterm 视图**（index.html:1782 文案 vs :2928 实现，P1-6）。
2. 连接失败（如该 Agent 类型无原生 resume）→ 只有 toast「终端连接失败」，无原因、无重试（console.go:443 在 WS Upgrade 前就返回 409/500，浏览器只能看到 1006）。

---

## 4. 优化点清单（10 条，按收益/成本排序）

> 约定：每条含「路径步骤 / 当前 / 问题 / 改为 / 为什么 / 验收」。**未标注「新增」的均为现有功能范围内的修复**，不新增业务能力。

### P0-1 恢复态待批卡片：信息不足时不得可判决

- **路径**：路线 B 第 1 步；路线 F 第 1 步（daemon 重启后进入放行台）。
- **当前**：WS 实时卡片含完整上下文（`command`、`options`、`question`、`task_prompt`、`session_title`、`recent_messages`）。重启后 `initialLoad` 用 `GET /api/permission-requests?outcome=pending` 合并，映射成 `{command: r.commandPattern, capabilities:["answerable"]}`（index.html:2871），把 `CommandPattern`（risk.go:189：终端工具只取命令前两个分词，如 `git push`）当成完整命令，且硬编码 `answerable` 让四按钮可用；**同一段硬编码在 `refreshPending`（:1206）里重复出现**，跨标签同步时同样把不完整卡片当成可判决；后端 `ResolvePermission` 在内存缺失时会从 DB 重建 pending 并**真的执行判决**（acpclient/adapter.go:1058）。
- **证据（表结构）**：`permission_requests`（`internal/acpclient/migrate_init.sql`）只有 `request_uid / session_id / tool_call_id / tool_name / risk / command_pattern / reason / outcome / option_id / created_at / decided_at`——**没有完整命令、没有 options 集合、没有 question/task_prompt/recent_messages**，所以重启后的卡片在数据层面就不可能信息自足，不是前端漏渲染。
- **问题**：审计者以为看到的是完整命令，实际是截断模式串；用户可能在信息缺失下放行高危命令；风险等级、选项、来源会话上下文全丢。
- **改为**：①`permission_requests` 持久化判决所需字段（完整 command/mainArg、options、risk、reason、session 标题/cwd、question、task_prompt、recent_messages 摘要）；②`GET /api/permission-requests` 与 WS 事件**同一 DTO**（字段名一致，前端不再两套映射）；③前端：字段缺失的卡片渲染为「信息不完整 · 仅可查看」，隐藏四按钮，提示「该请求来自重启前，需回到原窗口处理」；④`capabilities` 由后端按数据完整度计算，前端不硬编码。
- **为什么**：放行是唯一真正有破坏力的动作，宁可少一个按钮，不可少一条命令。
- **验收**：
  1. 构造 daemon 重启前的 pending 请求 → 打开控制台 → 卡片显示完整命令与选项（若数据存在），或显示「信息不完整 · 仅可查看」且无判决按钮；
  2. `curl` 对该 id 提交 decision → 服务端返回明确拒绝（非 200 成功）；
  3. 实时请求与恢复请求的 DTO 字段集一致（对比 JSON 键）；
  4. 三语下「信息不完整」文案均存在。

### P0-2 事件流：可见条数、已加载条数、导出范围三者对齐

- **路径**：路线 B 之后的排查；事件流视图 → 点「加载更多」→ 导出 CSV。
- **当前**：`loadEventHistory`（index.html:1955）按游标翻页写入 `S.events`，但 `renderTimeline`（:1934）固定 `slice(-300)`；`S.events` 超过 2000 条被 `onEvent` 裁掉；磁贴 `#tileEvents` 显示的是 `S.events.length`（:1585）；`exportEventsCSV`（:1990）导出 `filteredEvents()`（已加载集合），与屏幕上 300 条不一致且无任何说明；游标耗尽后按钮文案回到「加载历史」，再点会重新拉最新一页。
- **问题**：用户点了「加载更多」看不到新内容（历史被渲染窗口吞掉），以为功能坏了；导出结果无法解释；计数口径与「事件总数」不符。
- **改为**：①时间线渲染**全部已加载**事件（配合虚拟滚动或分片渲染，至少允许向上滚动查看更早）；②`eventHasMore=false` 时按钮变为「已全部加载」并禁用；③计数文案改为「已载入 N 条（上限 2000）」，达到上限时提示；④导出文件名与 toast 标注「导出已加载 N 条」；⑤「清空并回到最新」入口，避免用户迷失。
- **为什么**：事件流是事后追责的唯一入口，可见性与导出范围必须自证。
- **验收**：
  1. 连续点「加载更多」直至耗尽：按钮显示「已全部加载」且禁用，时间线可滚动到最早一条；
  2. 导出 CSV 行数 = 界面显示「已载入 N 条」的 N；
  3. 事件超过 2000 时出现上限提示；
  4. 切过滤器后游标重置，行为一致。

### P0-3 多标签会话令牌：leader 续期 + 新标签接管 + 可执行恢复指引

- **路径**：路线 F 第 2、3 步（复制链接新开标签 / 两个标签同时在线 / 关掉唯一标签后重开）。
- **当前**：TOKEN 只存 `sessionStorage`（index.html:761），跨标签不共享；每个标签各自跑 `renewConsoleSession`（:1278，间隔 ≈7h55m）；`handleConsoleRefresh` 轮转时 `delete` 旧 token（console_auth.go:162），**无宽限期**；引导码首次成功即烧毁（:127），前端也没有登出入口；`setupCrossTabSync`（:1189）只广播规则/记忆/审批/任务刷新，不含令牌。
- **问题**：①新标签（Ctrl+L、复制 URL、关掉再开）必然卡登录页，而引导码已不可用 → 用户只能重启 daemon；②两个标签同时在线时，先轮转者把另一个踢下线，操作中途丢失上下文；③恢复指引缺失。
- **改为**：①`localStorage` 存令牌 + `BroadcastChannel` 广播轮转结果，**同一时刻只有一个标签执行续期**（leader，租约 + 心跳）；②新标签启动时先向同源已登录标签请求令牌（握手消息），拿到即接管，不再要求引导码；③轮转后旧 token 保留 60s 宽限（服务端），容忍在途请求；④所有标签都无令牌时，登录页给出可执行指引：「引导码已使用；请在 daemon 启动日志/桌面壳重新获取，或重启 daemon 获取新码」，并给「刷新页面」按钮；⑤明确安全边界：令牌仍在会话级存储，不写 cookie、不上传。
- **为什么**：控制台是本机单人工具，多标签是常态而非例外；把「重新登录」当解法等于让用户重启进程。
- **验收**：
  1. 已登录标签 A 打开新标签 B → B 无需输入引导码直接进入，视图正确；
  2. A、B 同时在线跨越一次轮转周期（可用缩短 TTL 的测试开关）→ 两者都保持登录，无 401；
  3. 关闭全部标签后重开 → 显示第 ④ 条指引，且指引文案与真实恢复路径一致（不出现「在设置中配置」类死路）；
  4. 旧 token 在轮转后 60s 内仍可用，之后 401。

### P1-4 任务状态词典：排队不再是 idle，筛选与药丸、会话状态三语一致

- **路径**：路线 C 第 2 步（任务页 → 筛选「排队中」）。
- **当前**：`mapTaskState`（index.html:1575）没有 `queued` 分支，落到 `default: return "idle"`；`renderTasks`（:1516）里的过滤式 `S.tasks.filter(x => mapTaskState(x.state || "queued") === S.taskFilter)`（:1541）把映射后的值跟筛选项值 `queued` 比较 → **选「排队中」永远空**；`pillFor`（:1567 调用）直接把状态字符串当文案（`idle`/`running` 等英文）；会话侧 `mapState`（:1485）不认 `awaiting_input`，fork 出来的会话（console.go:353 建为 `awaiting_input`）显示 `idle`。
- **问题**：用户刚派发的任务在「排队中」看不到，怀疑没派发成功；英文药丸混在中文界面里；fork 会话看起来「空闲」，与「刚创建」矛盾。
- **改为**：①新增 `queued → "queued"` 映射与 `s-queued` 药丸（蓝色）；②建立单一状态词典（queued/running/waiting_approval/finished/failed/cancelled/dead/awaiting_input），中文「排队中/运行中/等待放行/已完成/失败/已取消/疑似失联/待输入」，EN/JA 同步；③`mapState` 补 `awaiting_input → idle`（或新增「待输入」），与后端 `status` 枚举逐一对齐并加断言；④筛选值直接使用后端原始 state，避免二次映射。
- **为什么**：状态是第一眼信息，映射错会让用户对系统失去信任。
- **验收**：
  1. 派发一条任务后立刻筛「排队中」→ 可见该行，药丸为「排队中」；
  2. 切 running/finished/failed/cancelled 筛选，各自结果与后端 `GET /api/tasks` 的 state 分布一致；
  3. fork 会话在会话页显示「待输入」而非「idle」；
  4. 三语切换后药丸与筛选文案全部本地化，无英文残留（`grep` 渲染文本无 `idle|running|queued` 直出）。

### P1-5 会话回看：详情内可加载更早，工具入参可完整查看

- **路径**：路线 D 第 1、2 步（会话页 → 展开 → 往上翻 / 点工具轨迹）。
- **当前**：详情的事件尾取 `S.events.filter(e => e.session_id === s.id).slice(-50).reverse()`（index.html:1858），即**全局事件窗口**里该会话最近 50 条，而非该会话完整历史；`fetchSessionEvents`（:1904）一次性取 `limit=500` 存 `S.eventsBySession`，只喂给回话气泡，无分页；**每条回话气泡自身 `max-height:220px; overflow:auto`**（:1848），长回话被塞进一个 220px 的内嵌滚动框；工具轨迹来自 `/api/tool-calls?sessionId=`（`fetchToolCalls` :1893 传了 `limit=50`，但服务端 `handleToolCalls`（server.go:556）**完全不读 limit**，返回全部），每行只把 `rawInput` 放进 `title` 属性并把可见文本截 80 字符（:1862）。
- **问题**：长会话只能看到尾部，且「加载更多」不存在；用户无法判断 agent 到底执行了什么参数；220px 内滚让回话像被裁切。
- **改为**：①详情页统一数据源：会话事件走 `/api/events?session=&limit=&before=` 游标，提供「加载更早」按钮与「已到会话起点」态；②工具轨迹行可展开显示完整 `rawInput`（格式化 JSON，可复制）；③气泡区改为随详情滚动（保留单条最大高度），并给「全部回话」折叠开关；④详情顶部显示「已加载 X / 共 Y 条」（Y 由后端 count 返回，缺失则显示「已加载 X」）。
- **为什么**：回看是排查「agent 为什么这么做」的唯一手段，尾部 50 条不足以复盘。
- **验收**：
  1. 一个 >200 条事件的会话，连续点「加载更早」可翻到第一条，按钮随后显示「已到会话起点」并禁用；
  2. 点任一工具轨迹行可看到完整入参（JSON 可复制），不再是 80 字符；
  3. 详情滚动到底部不出现内容被裁切的观感（气泡不再单独 220px 内滚）；
  4. 顶部计数与实际加载条数一致。

### P1-6 会话动作能力化：fork 不显示「继续」，终端文案与实现一致，失败可重试

- **路径**：路线 H 第 1、2 步；路线 D 的会话行按钮区。
- **当前**：`renderSessions`（index.html:1756）用 `canContinue = !dead && !managedTask`（:1770）、`canFork = !dead`（:1771）判断，**未排除 `origin === "fork"`**，而 `handleSessionContinue` 对 fork 直接 409（console.go:616）；按钮文案「在系统终端打开」实际调用 `openTerminal`（:2928）打开**内嵌 xterm**，后端 `POST /api/sessions/{id}/terminal`（console.go:409）无前端调用；`openTerminal` 在建 WS 之前就把状态写成「已连接」；终端 WS 在 Upgrade **之前** `pty.NewSession`（console.go:467），失败返回 409/500，浏览器只看到 1006，前端仅 toast「终端连接失败」，无原因、无重试。
- **问题**：点了会失败的动作照常可点（fork 继续、fork 终端）；文案承诺「系统终端」却给网页终端；失败后无路可走，只能回会话页重进。
- **改为**：①后端在 `GET /api/sessions` 每行返回 `capabilities: {continue, fork, terminal, reason}`，前端只按能力渲染按钮与禁用理由（fork：continue=false、fork=false、terminal=false，reason=「分叉副本没有接入的 agent」）；②文案改为「打开内嵌终端」，若保留系统终端入口则单独按钮并直连 `/api/sessions/{id}/terminal`；③WS 升级成功后由服务端先发一帧结构化 `{type:"error"|"ready", reason}`，前端据此展示原因；④终端页提供「重新连接」按钮与「返回会话」入口；⑤连接中状态为「连接中…」，`onopen` 后才变「已连接」。
- **为什么**：可点即承诺；失败必须给出下一步。
- **验收**：
  1. fork 会话行不出现「继续此会话」「分叉继续」「打开内嵌终端」，悬停显示原因；
  2. 支持 resume 的会话点击后按钮文案与实际界面一致（内嵌终端）；
  3. 对一个不支持终端的 Agent 类型点击 → 页面显示具体原因（如「该 Agent 类型无原生交互式恢复命令」）与「重试」按钮，而非仅 toast；
  4. 终端连接过程中状态文案为「连接中…」，成功后变「已连接」，断开后变「已断开 · 重试」。

### P1-7 通知：状态不撒谎，点击能定位

- **路径**：路线 G 第 1、2 步（设置 → 开启桌面通知；收到通知 → 点开）。
- **当前**：`btnNotifyEnable`（index.html:2496，:2501 先写 `tarmac.notifyDesktop=1`）随后 SW 注册、`pushManager.subscribe`、`POST /api/push/subscribe` 三步整体 `catch{}` 静默，仍 toast「桌面通知已开启」；`#cfgNotifyPush` 的「已开启 · SW/tab」只读本地布尔（:2154），`S.pushSupported` 仅代表服务端具备能力；`maybeNotify` 的 `onclick` 对所有事件一律 `window.focus(); setView("desk")`（:2222），不选具体请求/任务/会话。
- **问题**：后台推送实际未生效却显示已开启，用户关掉标签后收不到通知也不知道为什么；点「任务完成」通知跳到放行台，还要自己找任务。
- **改为**：①三步分别记录结果，全部成功才显示「后台推送已开启（SW 已订阅）」；部分成功显示具体断点（如「权限已授予，但服务端未登记订阅」）与「重试」；②状态区分「浏览器通知 / 后台推送 / 服务端通道」三行，各自真实；③通知点击按事件类型路由：`permission_request` → 放行台并选中该 request；`task finished/failed` → 任务页并高亮该行；`status failed/dead` → 会话页展开该会话；`error` → 事件流按该会话过滤；④目标不存在（已被处理/已删除）时 toast 说明并落到对应列表。
- **为什么**：通知的价值在于「点一下就到现场」，谎报状态比没有状态更糟。
- **验收**：
  1. 模拟 `pushManager.subscribe` 失败 → 设置页显示失败原因与「重试」，不再显示「已开启 · SW」；
  2. 三步全部成功后显示「已订阅」，`GET /api/notify/status` 的 `push_subscribers` 增加；
  3. 点击「任务完成」通知 → 落到任务页且该行高亮/滚动可见；点击待批通知 → 放行台该卡片被选中；
  4. 目标已被处理时给出提示且不留在空白页。

### P1-8 破坏性操作：删除可撤销、提交有幂等、连点有锁

- **路径**：路线 E 第 1 步（规则/记忆删除）；路线 C 派发与路线 D「分叉继续」。
- **当前**：`delRule`/`delMemory`（index.html:2415/:2431）点击即 `DELETE`，仅按钮短暂 disabled，无确认、无撤销；`sessionFork`（:2482）点击即 POST，**无进行中锁、无 Idempotency-Key**，连点产生多个 fork；`sendContinue`（:2260）无 Idempotency-Key，网络重试可能重复派发；派发按钮同样无幂等。
- **问题**：误删规则会立即改变后续放行行为且不可恢复；连点产生重复会话/重复任务。
- **改为**：①删除走「二次确认（含对象摘要）+ 5s 撤销条」，撤销用同一 id + Idempotency-Key 重建；②所有写操作带幂等键（fork、continue、dispatch），服务端 `idempotent` 中间件覆盖；③请求进行中按钮禁用并显示 spinner，防连点；④规则删除后在审批记录里留痕（谁删的、何时）。
- **为什么**：规则表是放行策略本身，误删等于改了安全策略。
- **验收**：
  1. 删除规则 → 出现撤销条 → 5s 内撤销 → 规则恢复且 id 不变；
  2. 双击「分叉继续」只产生 1 个 fork；
  3. 断网重试派发不产生重复任务（同幂等键返回同一 task id）；
  4. 删除后审批记录出现对应条目。

### P2-9 导航、渲染与界面自证：视图可恢复、重绘不吞焦点、文案与语义一致

- **路径**：任意视图按 F5；放行台键盘 j/k 连续切换；看板磁贴与放行台快捷键提示的阅读。
- **当前**：`setView`（index.html:2350）只切 class，不写 `location.hash`/history，刷新后一律回看板；`renderAll`（:1497）在**每个 WS 事件**上整块重建 11 个区域（`innerHTML`），放行台的键盘焦点、文本选择、滚动位置随之丢失；另有 30s 定时器 `if (TOKEN && S.sessions.length) renderAll();`（:2972）**只为「假活检测」重算状态丸就整页重绘**。
- **补充事实（同一条路径上的文案/口径不一致）**：①磁贴「在线 Agent」（index.html:382）实际是 `S.sessions.kind ∪ S.agents.kind` 的去重计数（:1597-1599），而 `GET /api/agents` 只返回已注册的 kind、没有 online/lastSeen 字段（console.go:178）——**没有任何在线态数据源**，磁贴却叫「在线」；②磁贴「事件总数」（:385）显示 `S.events.length`（:1596），即**已载入条数**（初始 ≤200，上限 2000），与 P0-2 同源；③放行台提示「↑/j 上一条、↓/k 下一条」（:416 及 :928 词典），而代码 `j`/`ArrowDown` 是**下一条**、`k`/`ArrowUp` 是**上一条**（:2792/:2799）——提示与行为相反。
- **问题**：刷新丢上下文；键盘用户在事件频繁时无法稳定选中卡片；「在线 Agent」与「事件总数」两个数字都无法自证含义，用户按提示按 j 会往下走、以为键位坏了。
- **改为**：①视图与选中对象写入 `location.hash`（如 `#desk/req_123`），启动时恢复；②渲染改为增量：只更新变化区域，保留 `document.activeElement` 与滚动位置（至少放行台卡片不重建、只改内容）；③`renderAll` 按 dirty 标记分域执行，去掉 30s 全量重绘（改为状态校验）；④磁贴改名与语义对齐：「在线 Agent」→「已接入 Agent 类型」（并加 title 说明不含在线态），「事件总数」→「已载入事件」（含上限提示）；⑤快捷键提示按实际行为改写为「↑/k 上一条、↓/j 下一条」，三语同步。
- **为什么**：控制台是长时间挂着的页面，稳定性比一次渲染速度更重要。
- **验收**：
  1. 在会话页刷新 → 仍在会话页且展开的会话保持展开；
  2. 放行台按 j 连续切换 10 次，焦点不丢、滚动不跳；
  3. 高频事件（>10 条/秒）下卡片不闪烁，输入框内容不被清空；
  4. 磁贴文案与 `GET /api/agents`、`S.events.length` 的实际语义一致（三语）；按提示的 j/k 方向操作与选中移动方向一致（j 向下、k 向上）。

### P2-10 错误提示：字段级、可执行、不指死路

- **路径**：路线 C 派发空表单；设置页「通知测试」失败；任何 toast 型错误。
- **当前**：`btnTaskDispatch`（index.html:2540）在 cwd 或 prompt 任一为空时统一 toast「请输入新任务内容」，不指出哪个字段、无 `aria-invalid`；`friendlyError`（:1297）把「no webhook notifier configured」翻成「请在设置中配置飞书或企业微信 webhook」，但设置页**没有配置入口**（只能启动参数，console.go:285）；后端大量错误（409 冲突、终端 409）未本地化。
- **问题**：用户按提示去设置页找不到任何可配置项，形成死路；表单错误无法定位。
- **改为**：①表单校验逐字段：cwd 空 → 输入框红框 + 「请选择或输入工作目录」并 focus；prompt 空 → 对应文案；②通知类错误改为可执行指引：「未配置通知通道：请用 `-feishu-webhook` 或 `-wecom-webhook` 启动 daemon 后重试」，并附「查看启动参数」说明链接（指向 README 对应章节），**不新增设置页配置能力**（见 §6）；③后端 409/400 的 `error` 增加 `code` 字段，前端按 code 本地化（三语）。
- **为什么**：错误文案的唯一标准是「用户看完知道下一步做什么」。
- **验收**：
  1. cwd 空提交 → cwd 输入框高亮并获得焦点，提示指向该字段；
  2. 未配置 webhook 时点测试 → 提示含具体启动参数名，且不出现「在设置中配置」；
  3. fork 继续失败、终端 409 均有中文/英文/日文可读文案（非原始 error 字符串）；
  4. 所有 toast 错误文案经三语走查，无未翻译英文。

### 优先级与迭代建议

| 迭代 | 内容 | 预估 | 依赖 |
|---|---|---|---|
| R1（1 周，安全与正确性） | P0-1、P0-2、P0-3 | 后端 DTO/持久化 + 前端三处改造 | 需要 DB 迁移（新增列，向后兼容） |
| R2（1 周，日常高频） | P1-4、P1-5、P1-6 | 状态词典、会话分页、能力字段 | 依赖 R1 的 DTO 约定 |
| R3（1 周，体验收口） | P1-7、P1-8、P2-9、P2-10 | 通知三态、幂等与撤销、hash 路由、字段校验 | 可与 R2 并行 |

每条优化点上线门槛：三语文案齐全 + 上述验收用例全部通过 + 不引入新的「待确认」项。

---

## 5. 验收总则

1. 所有验收用例可在本机用 `go run ./cmd/agenthubd` + 浏览器复现，不依赖外部服务（通知类用 `/api/notify/test` 的 501 分支模拟未配置）。
2. 每条改动附截图或录屏（三语各一张关键态）。
3. 回归范围：放行判决（四条 + 二次确认）、任务派发/重试/取消/暂停、会话导出、规则/记忆 CRUD、事件导出、终端连接。
4. 性能底线：放行台在 200 条待批 + 10 条/秒事件下，键盘选中响应 < 100ms。

---

## 6. 功能边界与不做（明确排除）

- **不做**设置页 webhook 配置表单（P2-10 只改指引）：当前后端仅支持启动参数，新增配置面属于「新增需求」，需单独立项并配套密钥存储方案。
- **不做**服务端全量事件/审批导出（P0-2 只对齐「已加载」语义）。
- **不做**多用户、角色权限、审计签名（当前是单人本机工具，`instance_id` 恒为 `hub`）。
- **不做**移动端/响应式重排（控制台定位为桌面宽屏）。
- **不做** fork 会话接入 agent 的运行时改造（P1-6 只把「不可继续」显式化）。
- **不做**把令牌持久化到 `localStorage` 之外的更强方案（如 cookie / 系统凭据）——P0-3 的 localStorage 仍限同源、会话级语义，安全性不降低（不新增跨设备共享）。
- **不做**审批记录分页（`GET /api/approvals` 固定 100 条；若审计需要全量，属新增需求，见待确认 Q3）。
- **不做**「Agent 在线态检测」（P2-9 只把磁贴文案改为「已接入 Agent 类型」；真正的在线态需要后端 `lastSeen`/心跳与 `/api/agents` 契约扩展，属**新增需求**）。

### 6.1 明确标注为「新增」的需求（不属本次优化，需单独立项）

以下条目在做现状走查时被识别出来，但**超出「修好已有功能」的范围**，故只登记、不在本 PRD 的 10 条内实施：

| 编号 | 新增需求 | 为什么不算优化 | 前置条件 |
|---|---|---|---|
| N-1 | 设置页可视化配置飞书/企微 webhook 与推送开关 | 后端当前只能靠启动参数（`-feishu-webhook`/`-wecom-webhook`，console.go:285），需要新增写接口 + 密钥落盘方案 | 先确定密钥存储（OS 凭据/加密文件）与权限模型 |
| N-2 | Agent 在线态/心跳与 `/api/agents` 契约扩展 | 现有接口只有 `kind`，没有任何在线数据源（console.go:178） | 需要在 ACP 侧增加 lastSeen 上报 |
| N-3 | 审批记录全量分页与时间范围筛选 | `GET /api/approvals` 固定 `limit`（server.go:614），全量导出属新增能力 | 需要 count 接口与索引评估 |
| N-4 | 放行台批量判决（多选后一次放行/拒绝） | 当前是单卡逐条判决，批量属于新的交互与新的风险面 | 需要明确「批量永久放行」的安全策略 |
| N-5 | 会话删除/归档 | 无 `DELETE /api/sessions` 路由（server.go:307-316 无该路由） | 需要数据保留策略与审计留痕 |

---

## 7. 待确认（无法从代码断定，需产品/作者确认）

- Q1（已部分自答）：`internal/acpclient/types.go:15-23` 的会话状态常量为 `active / running / awaiting_approval / awaiting_input / completed / failed / closed`，**没有 cancelled**；`cancelled` 只存在于任务侧（`types.go:188 TaskQueued` 同族的 task 状态）。因此 `mapState` 缺 `cancelled` 不构成缺陷，真正的缺口是 `awaiting_input`（P1-4 已覆盖）。仍需作者确认：会话是否可能被写成 `cancelling` 中间态（代码未见）。
- Q2：同一会话并发打开两个内嵌终端时，`console.go` 的 `ptySessions` map 以会话 id 为键互相覆盖，旧连接 `defer delete` 可能删掉新连接记录——是否需要「单会话单终端」限制？（代码存在此风险，未实测）
- Q3：审批记录 100 条上限是否满足审计场景？若需全量，属新增需求（分页/时间范围）。
- Q4：`#tileEvents` 的语义应为「已载入」还是「服务端总数」？本 PRD 按「已载入 + 上限提示」处理，若产品要求总数需后端加 count 接口。
- Q5：桌面壳（`desktop/main.js`）是否应接管「新标签无令牌」场景（例如壳内注入令牌）？本 PRD 仅要求网页端自洽。

---

## 附录 A：优化点与代码位置对照

| 编号 | 关键位置 |
|---|---|
| P0-1 | `internal/server/web/index.html:1206`（refreshPending 同款硬编码）/`2871`（DB 合并）、`internal/acpclient/risk.go:189`（CommandPattern）、`internal/acpclient/adapter.go:1058`（DB 兜底执行）、`internal/server/server.go:570`、`internal/acpclient/migrate_init.sql`（表缺列） |
| P0-2 | `internal/server/web/index.html:1934/1955/1990`（渲染窗口、游标、导出）、`internal/server/console.go:93`（分页与 ring 回退） |
| P0-3 | `internal/server/web/index.html:761/1189/1278`、`internal/server/console_auth.go:89/127/149/162`、`internal/server/server.go:308` 附近 |
| P1-4 | `internal/server/web/index.html:1485/1516/1541/1567/1575`、`internal/server/console.go:353`（fork 建会话 awaiting_input） |
| P1-5 | `internal/server/web/index.html:1825/1848/1858/1862/1893/1904`、`internal/server/server.go:318/556`（`/api/tool-calls` 忽略 limit） |
| P1-6 | `internal/server/web/index.html:1756/2928`、`internal/server/console.go:409/443/467/494` |
| P1-7 | `internal/server/web/index.html:2150/2154/2184/2222/2496`、`internal/server/console.go:256/285/539` |
| P1-8 | `internal/server/web/index.html:2260/2415/2431/2482`、`internal/server/server.go:320`（idempotent 中间件仅覆盖部分路由） |
| P2-9 | `internal/server/web/index.html:382/385/416/928/1497/1596/1597/2350/2792/2799/2972`、`internal/server/console.go:178`（`/api/agents` 无 online 字段） |
| P2-10 | `internal/server/web/index.html:1297/2540`、`internal/server/console.go:285` |
