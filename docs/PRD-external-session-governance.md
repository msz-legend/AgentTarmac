# PRD · 全 Agent 会话事件提示与手机操作闭环

- 版本：v0.4（补充"OpenRouter 80% 使用量优先支持名单"，待评审）
- 日期：2026-12-22
- 项目：`D:\DevTools\AgentHub`（daemon + 控制台）与 AgentTarmac 手机 APP（`android/` WebView 瘦客户端）
- 术语：全文统一称 **AgentTarmac**；代码中的历史标识符（`agenthubd`、`agenthub-connect`、`AGENTHUB_TOKEN`、`AgentHubBridge`）保留实际名称，不代表重命名。
- 需求原文（v0.2 verbatim）：「不要全流程，只做电脑上面所有 agent 的一个提示功能。目标是让 AgentTarmac 感知电脑上所有 Agent 的会话，包括非 AgentTarmac 发起的会话；以当前已接入的 Claude Code · Codex · OpenCode · hermes 为事实基础，但范围是所有 Agent 会话。当会话出现审批、需要澄清或者会话结束时，事件要触发到 AgentTarmac 项目，并推送给 AgentTarmac 手机 APP 相应提醒，让用户能在手机上操作，推动整个任务的执行。其余功能全部去掉，不写全流程管理、进程接管、续跑/终止控制；上一轮缺陷作为边界：审批已可闭环但有 daemon 重启后判决回传缺口，管理能看不能控，澄清没有 ask_user/elicit 通道，需作为新增设计。」
- 需求原文（v0.3 补充）：「补充并修订『本地 Agent 配置接入』需求……让 AgentTarmac 感知电脑上所有 Agent 的会话，包括非 AgentTarmac 发起的会话；以当前已接入的 Claude Code · Codex · OpenCode · hermes 为事实基础，但范围是所有 Agent 会话。新增配置口子，让用户接入本机安装的其他这种 Agent：先核对现有配置机制并优先复用，写清入口、配置项、添加/启用/停用/删除流程、与三类事件来源的映射、校验失败与待确认项；不要写死为四类，也不要写成自动发现或接管进程。若现有 PRD/代码无法确认入口或字段，标注待确认，不臆造已实现能力。」（背景：「magpie 上面的 agent 这些 agent 之后可能都会接到我这个 agent tarmac 里面」——作为未来接入来源的提示，本 PRD 不假定 magpie 的具体协议。）
- 需求原文（v0.4 补充，verbatim）：「其实不用搞这么复杂。我们可以看Open Router里面的排行榜，看看相关Agent APP有哪些排名靠前的；我们支持80%使用量的这些Agent就可以了。」以及「把它加到prd里面吧」。
- 结论口径：本 PRD 只覆盖**提示 + 手机操作推动执行**这一条主线；所有现状判断以项目代码为准，无法确认处标「待确认」。

---

## 1. 背景与目标

### 1.1 背景

用户在电脑上同时使用多种 Agent（终端里的 Claude Code / Codex，以及经 ACP 接入的 OpenCode / Hermes）。这些会话中很多**不是 AgentTarmac 发起**的，但用户希望：当这些会话出现**需要审批、需要澄清、会话结束**三类事件时，都能**触达 AgentTarmac**，并由 AgentTarmac **推送到手机 APP**，让用户在手机上即可操作、推动任务继续，而不必守在电脑前。

上一轮调研结论（作为本 PRD 的边界事实，不展开为需求）：

| 层 | 现状 | 本 PRD 的定位 |
|---|---|---|
| 审批 | 已能闭环（hook 上报 → 放行台 → 判决回传），但 daemon 重启后判决回传有缺口 | **复用现有闭环**，缺口作为异常边界处理（§6），不重做审批 |
| 管理 | 能看不能控 | **非目标**，不纳入本 PRD |
| 澄清 | 没有 `ask_user` / `elicit` 通道 | **作为新增设计**（§3.3），设计"感知与提醒"的最小闭环，不实现 agent 侧协议扩展 |

### 1.2 目标

1. **感知**：AgentTarmac 能感知电脑上**所有 Agent 的会话**，无论是否由 AgentTarmac 发起；以已接入的 4 种（Claude Code / Codex / OpenCode / Hermes）为事实基础，设计上不绑定具体 Agent 类型。
   1.1 **配置接入（新增）**：提供配置口子，让用户把本机安装的其他 Agent（含 magpie 等上游后续接入的 Agent）手动登记进来；登记后即可被"感知"，不写死为四类、不做自动发现、不接管进程。见 §3.5。
   1.2 **优先支持名单（新增）**：以 OpenRouter Coding Agents 排行榜为依据，优先支持覆盖约 80% 使用量的头部 Agent（Top 6 = 81.8%，含已接入 Codex 共 Top 7 = 85.8%）；名单内的接入方式只取官方路径、复用现有机制，名单外的仍可经 §3.5 配置口子接入。受"仅用官方路径、避免第三方开源 adapter"约束，当前已打通 5/7（≈59.0% 累计占比），pi 与 Strix 待定。见 §3.6、§8.11。
2. **触发**：三类事件（审批 / 需要澄清 / 会话结束）发生时，事件进入 AgentTarmac 项目（daemon 的 bridge/事件系统）。
3. **推送**：AgentTarmac 将事件推送到手机 APP，形成对应提醒。
4. **操作闭环**：用户能在手机上执行关键操作（放行/拒绝、回答澄清），推动任务继续执行。

### 1.3 非目标（明确不做）

- 不做全流程会话管理（会话列表治理、批量操作、导出等）。
- 不做进程接管：不接管正在运行的 agent 进程（已被 `docs/SESSION-CONTROL-RESEARCH.md:13` 判定不可行）。
- 不做续跑 / 终止控制：不新增 continue / terminal 能力。
- 不修改 hook 的 fail-closed 语义与 10 分钟超时值（`internal/acpclient/adapter.go:201-204`）。
- 不实现 agent 侧 `ask_user` / `elicit` 协议扩展（澄清仅做"感知 + 提醒 + 手机回答入口"的最小设计，agent 侧支持标为前置条件）。
- 不改动 daemon 的网络绑定与授权模型。
- **配置口子不做自动发现**：不扫描本机进程/可执行文件自动登记；Agent 由用户显式添加。
- **配置口子不做进程接管**：不负责启动/停止/托管 Agent 进程（沿用 `docs/SESSION-CONTROL-RESEARCH.md:13` 的不可行判定）；登记项只描述"如何把该 Agent 的事件送进来"。
- **配置口子不做全流程管理**：不提供会话治理、批量操作、任务编排等能力；配置内容只服务于"三类事件能否触达 AgentTarmac"。

---

## 2. 用户角色与核心场景

| 角色 | 描述 | 诉求 |
|---|---|---|
| 终端开发者 | 在电脑上自行运行 Claude Code / Codex / OpenCode / Hermes，会话非 AgentTarmac 发起 | 不必守在电脑前，事件发生时手机能收到提醒并操作 |
| 手机操作者 | 持有配对后的 AgentTarmac APP | 收到审批/澄清/结束提醒，点开即可操作，推动任务继续 |
| 本机配置者 | 电脑上还装了其他 Agent（如 magpie 上游的 CLI / ACP Agent），需让其事件也进入 AgentTarmac | 手动添加/启用/停用/删除一条 Agent 配置，无需改代码或重启整个系统 |

核心场景：

- **场景 A · 审批**：终端会话触发工具调用审批 → 手机收到"待放行"提醒 → 用户点放行 → agent 继续执行。
- **场景 B · 需要澄清**：会话中 agent 需要用户补充信息 → 手机收到"需要澄清"提醒 → 用户点开查看并回答 → 会话继续。
- **场景 C · 会话结束**：会话完成 / 失败 / 关闭 → 手机收到"会话结束"提醒 → 用户点开查看结果摘要。
- **场景 D · 接入新 Agent**：用户在本机新装一个 Agent → 在 AgentTarmac 设置页添加一条配置（填 kind + 接入方式）→ 该 Agent 会话触发三类事件时，手机同样收到提醒并可操作。

---

## 3. 三类触发与事件来源（代码事实）

### 3.1 已接入的 Agent 类型（事实基础）

- `claude_code`（`internal/acpclient/claudecode_adapter.go:7`）、`codex`（`internal/acpclient/codex_adapter.go:5`）、`opencode`、`hermes`（`internal/acpclient/acp_kinds.go:12,18`）。
- 四种均在 daemon 启动时注册（`cmd/agenthubd/main.go:211-227`）；opencode/hermes 经 `agenthub-connect -agent-kind opencode|hermes -- … acp` 由 connector 驱动（`acp_kinds.go:4-7`）。
- 范围原则：**提示逻辑按"事件类型"实现，不按 agent_kind 分支**；任何能产生下述三类事件的 Agent 都应被感知，新增 Agent 只需注册 adapter，不改提示链路。

### 3.2 触发一：审批（permission_request）

- **来源**：
  1. hook 上报：`POST /api/hook/intake`（`internal/server/server.go:317`）→ `IntakeToolCall` → 无会话则建 `origin="attached"`（`adapter.go:217-236`）→ gate 落库 + 广播 `permission_request`。
  2. ACP 原生：`session/request_permission` 经 connector 转发（`internal/connector/connector.go:270-271,304-306`）或 adapter 直接处理（`adapter.go:892-1063`）→ 同一 gate。
- **进入 AgentTarmac**：`bridge.RecordFrameOut` 后广播，`server.go:204-244` 按风险级别触发飞书/企微/Web Push。
- **手机现有链路**：`index.html:1686-1706` 收到 `permission_request` → `AgentHubBridge.notifyApproval`（`android/.../AgentHubBridge.java:50-52`）→ `MainActivity.notifyApproval`（`MainActivity.java:367-372`）→ `ApprovalNotifier.post` 弹 heads-up 通知（`ApprovalNotifier.java:68-79`）→ 点击通知经 `EXTRA_OPEN_DESK` 直达放行台（`MainActivity.java:41,192-195`）。
- **状态**：**已闭环**，本 PRD 直接复用，不重做。

### 3.3 触发二：需要澄清（新增设计）

- **现状**：代码里**没有** `ask_user` / `elicit` 请求类型；adapter 支持的帧仅 `initialize / session/new / session/prompt / tool_call / tool_result / session/update / session/request_permission`（`adapter.go:144-162`）；`PermissionRequest.Question` 字段只是展示上下文，不是交互式提问。
- **本 PRD 新增设计**（最小闭环，不实现 agent 侧协议扩展）：
  1. 定义"需要澄清"事件：`clarification_request`，字段含 `requestId / sessionId / agentKind / question / cwd`。
  2. 事件来源（两条，按可用性选一，标待确认）：
     - **路径一（推荐，无需改 agent）**：复用 `session/update` 的 `status="awaiting_input"`（`types.go:18`）。当会话进入该状态时，由 daemon 生成 `clarification_request` 事件——含义是"agent 在等用户输入，但用户不在电脑前"。**待确认**：`awaiting_input` 是否真由 agent 在"提问"时发出，还是仅表示通用等待；需抓一次真实帧确认。
     - **路径二（需 agent 配合，列为前置条件）**：新增 `ask_user` / `elicit` JSON-RPC 方法，由 connector 的 `handleAgentRequest` 默认分支（`connector.go:285-300`）转发到 Hub。
  3. 手机回答入口：复用现有放行台卡片机制（§4），卡片类型增加"澄清"，提供输入框 + 提交；提交后走与审批判决相同的回传通道（§4.3）。

### 3.4 触发三：会话结束（session/update 终态）

- **来源**：`session/update` 携带 `status=completed / failed / closed`（`types.go:19-21`）或 `isComplete=true`，由 `adapter.go:1481-1541` 更新状态并 `emitLocked("session/update", …)` 广播。状态机见 `adapter.go:1547-1555`。
- **进入 AgentTarmac**：`server.go:245-263` 目前**仅对 `StatusFailed`** 触发飞书/企微/Web Push；`completed` / `closed` 未走服务端推送。
- **手机现有链路**：`index.html:2614-2655` 的桌面通知处理 `failed / dead / finished / task finished`，但 `AgentHubBridge` 只有 `notifyApproval` / `cancelApproval`（`AgentHubBridge.java:11-12`），**手机 APP 无会话结束通知**。
- **状态**：**部分存在**（仅 failed 的 Web Push），手机侧缺失。本 PRD 补齐三类终态的手机提醒（§4.1）。

---

### 3.5 本地 Agent 配置接入（新增）

> 本节是"感知所有 Agent 会话"的入口设计。先核对现有配置机制并**优先复用**，再给出必须新增的部分；凡代码无法确认的入口或字段一律标「待确认」，不臆造已实现能力。

#### 3.5.1 现有配置机制核对（代码事实）

| 机制 | 代码位置 | 现状 | 本 PRD 是否复用 |
|---|---|---|---|
| daemon 启动 flag / 环境变量 | `cmd/agenthubd/main.go:36-57` | 配置 addr/data/token/retention/relay/notify 等，**无 agent-kind 注册项**；四种 adapter 在 `main.go:211-227` **硬编码注册** | 复用其环境变量风格；agent 配置**不**塞进启动 flag |
| 控制台设置页 | `internal/server/web/index.html:598-686` | 只读展示 daemon 地址/token/版本/保留期/语言/通知开关；**无 Agent 配置入口、无写操作** | **复用该页面作为入口载体**（在设置视图新增分区），不新建独立页面 |
| Agent 列表接口 | `GET /api/agents`（`internal/server/console.go:178-190`、`server.go:345`） | 只读列出 `bridge.AgentKinds()` 当前已注册 kind；**无新增/修改/删除接口** | 复用为"已接入 Agent"的读接口；写接口为新增 |
| 连接器 kind 参数 | `agenthub-connect -agent-kind`（`cmd/agenthub-connect/main.go:35,61-69`） | kind 是**任意字符串**，默认 `claude_code`；opencode/hermes 即用此接入（`acp_kinds.go:4-7`） | **直接复用**：用户添加的 Agent 走同一个 connector，kind 取配置值，不写死四类 |
| kind 注册 | `Bridge.Register`（`internal/server/bridge.go:408-421`） | 任意非空字符串即可注册，重复则报错；`DispatchFrame` 按 kind 找 adapter（`bridge.go:458-491`） | **复用注册机制**：配置启用时据此注册，不新增第二套注册逻辑 |
| hook 安装脚本 | `cmd/hub-hook/install.go:16-35`、`main.go:43-61` | `hub-hook install/uninstall` 把 hook 写进 Claude Code `settings.json` / Codex `hooks.json`（`install.go:53-68`）；`agent_kind` 由 `-codex` 二选一（`main.go:191-196`） | 复用其"安装/卸载"思路与 fail-closed 语义；**不复用其二选一 kind 逻辑**（那是写死的） |
| 桌面壳连接器 | `docs/desktop.md:26-32` | 壳启动后自动为 opencode / hermes 拉起常驻 connector | 作为"配置后如何长期在线"的参考；新增 Agent 是否纳入常驻列表见 §8 待确认 |
| 配置持久化 | `internal/acpclient/db_init.go:35-75`、`migrate_init.sql:7-105` | SQLite 表只有 rules/tasks/ui_events/sessions/tool_calls/permission_requests/approval_history/approval_memory/notifications/migrations；**无 agent 配置表** | 需**新增**一张配置表；字段见 §3.5.2（待确认项见表后） |
| magpie 上游 | `qa/scripts/qa_cli_integrate.py:6,81,109,114,116` | 仅在 QA 脚本中出现：**模型路由上游**（opencode/hermes 经 magpie 调模型），不是 Agent 类型，**无注册/发现接口** | 不作为协议依据；用户背景"magpie 上的 agent 未来会接入"仅说明配置口子要通用，不假定其协议 |

结论：**可复用的**是"设置页入口 + `agenthub-connect -agent-kind` 任意字符串 + `Bridge.Register` 按 kind 注册 + hook install/uninstall 思路"；**必须新增的**是"可写配置项 + 持久化表 + 增删改启用停用接口 + 配置→事件来源的绑定"。

#### 3.5.2 入口与配置项

- **入口（复用现有）**：控制台设置页 `view-settings`（`index.html:598-686`）内新增"本地 Agent 接入"分区；沿用现有 token 鉴权与 WS 广播，不新建页面、不新增免鉴权入口。
- **配置项（新增）**：下表字段为本 PRD 的设计建议，**字段名与默认值待评审确认**（当前代码无对应字段，勿视为已实现）。

| 字段 | 含义 | 来源 / 约束 | 状态 |
|---|---|---|---|
| `kind` | Agent 标识，等同 `agenthub-connect -agent-kind` 的值 | 任意非空字符串；已注册则重复报错（`bridge.go:415-417`）；示例 `claude_code`/`codex`/`opencode`/`hermes`/用户自定义 | 新增（复用 connector 参数语义） |
| `displayName` | 设置页展示名 | 用户填写，仅展示 | 新增 |
| `attachMode` | 接入方式 | 枚举 `acp-connector`（走 §3.5.4 的 ACP 事件）或 `hook`（走 §3.5.4 的 hook 上报）；**默认待确认** | 新增 |
| `enabled` | 启用 / 停用 | 布尔；停用即 `Bridge` 不注册该 adapter，其事件不进提示链路 | 新增 |
| `connectCommand` | `acp-connector` 方式下启动 agent 的命令 | 参考 `agenthub-connect -command`（`main.go:36`）与桌面壳 `AGENTHUB_OPENCODE_PATH`（`desktop.md:42-43`）；**是否允许留空走 stdio 透传待确认** | 新增（待确认） |
| `hookEvent` | `hook` 方式下监听的事件 | 参考 `hub-hook install` 的 `PreToolUse`/`PermissionRequest`（`install.go:19-34`）；**新 Agent 的事件名待确认** | 新增（待确认） |

#### 3.5.3 添加 / 启用 / 停用 / 删除流程

1. **添加**：用户在设置页填 `kind`+`displayName`+`attachMode`+（按方式填 `connectCommand` 或 `hookEvent`）→ 提交到新增写接口 → 校验（见下）通过 → 落配置表 → 若 `enabled` 则调用 `Bridge.Register` 注册对应 adapter（`bridge.go:408-421`）→ 广播配置变更，设置页与 `GET /api/agents` 即时可见。
2. **启用**：把 `enabled` 置真 → 注册 adapter → 该 kind 的事件进入三类提示链路。
3. **停用**：把 `enabled` 置假 → 不再注册/不再消费该 kind 的事件；**不停止 agent 进程**（非目标），仅停止"被感知"。
4. **删除**：移除配置行 → 注销该 kind 的 adapter；对已产生的历史事件不影响（历史会话保留，符合现有保留期）。
5. **校验失败**：
   - `kind` 为空 → 拒绝（对齐 `bridge.go:410-412` 的空 kind 约束）；
   - `kind` 重复 → 拒绝并提示"已接入"（对齐 `bridge.go:415-417`）；
   - `attachMode` 非枚举值 → 拒绝；
   - `connectCommand` 无法执行 / `hookEvent` 无法产生已定义的三类事件 → 提示"该 Agent 的事件暂不能被感知"，**允许保存但标记 `status=unverified`**（待确认：是否允许保存未验证配置）；
   - 写接口统一返回明确错误码与文案，不静默失败。

#### 3.5.4 与三类事件来源的映射

| 接入方式 | 审批（§3.2） | 需要澄清（§3.3） | 会话结束（§3.4） |
|---|---|---|---|
| `acp-connector` | `session/request_permission` → gate（`connector.go:270-271,304-306`） | `session/update(status=awaiting_input)` 或 `ask_user`（路径一/二待确认） | `session/update(completed/failed/closed)`（`adapter.go:1481-1541`） |
| `hook` | `POST /api/hook/intake` → `IntakeToolCall`（`adapter.go:217-236`） | **待确认**：现有 hook 只覆盖工具调用审批，澄清事件无对应 hook 事件 | **待确认**：同上；需确认新 Agent 能否上报会话状态 |

- 映射原则：**配置决定"该 Agent 用哪种方式把事件送进来"，三类事件仍由 §3.2-3.4 的既有链路规范化处理，提示逻辑不按 kind 分支**（与 §3.1 一致）。
- 新增 Agent 只要能通过上述任一方式产出三类事件中的任意一类，即可被感知并提醒；某类事件无来源时，**该类提醒对该 Agent 不生效**，设置页给出说明，不臆造能力。

---

### 3.6 OpenRouter 80% 使用量优先支持名单（新增口径）

> 本节确定"先支持哪些 Agent"的优先级，不替代 §3.5 的配置机制。来源是 [OpenRouter Coding Agents Rankings](https://openrouter.ai/apps/category/coding)（Today 口径，数据截至 2026-12-21）与 [Apps 总榜](https://openrouter.ai/apps)（Most Popular 累计口径）；累计占比按 Today 前 50 项 token 合计 10,187.26B 计算。两种口径指向同一批头部 Agent。

#### 3.6.1 名单与接入方式映射

> 接入方式优先取 **ACP 官方目录（agentclientprotocol.com）登记路径**或**厂商官方 CLI 内置 ACP**；第三方开源 adapter 不纳入默认方案，避免供应链/数据外泄风险。

| # | Agent | Today tokens | 累计占比 | 官方接入路径 | 本项目现状 / 落地口径 |
|---|---|---|---|---|---|
| 1 | Hermes Agent | 2.25T | 22.1% | `hermes acp`（官方原生 ACP） | **已接入**：`acp_kinds.go:12,18`，复用 §3.5.4 `acp-connector` |
| 2 | pi | 2.12T | 42.9% | 官方 `@earendil-works/pi-coding-agent` 仅提供 `--mode rpc`，**非 ACP**（[Pi 文档](https://docs.earendil.com/pi/latest)）；ACP 官方目录登记的 `pi-acp` 为第三方个人仓库 `svkozak/pi-acp` | **未接入（待确认）**：按官方路径原则不引入第三方 adapter；rpc 协议适配待评估（§8.11） |
| 3 | Claude Code | 2.0T | 62.5% | hook `PreToolUse`；ACP 官方目录登记 `claude-agent-acp`（`zed-industries/claude-agent-acp`） | **已接入**：`cmd/hub-hook/install.go:16-35`，复用 §3.5.4 `hook` |
| 4 | Kilo Code | 896B | 71.3% | `kilo acp`（厂商官方 `@kilocode/cli` 7.10.0 内置） | **已打通**：`acp_kinds.go` 新增 `kilo_code` + `cmd/agenthubd/main.go:221` + `internal/tasks/tasks.go:270-271,592-611`；`agenthub-connect -agent-kind kilo_code kilo acp` 经 `session/new` 端到端验证通过 |
| 5 | Strix | 604B | 77.3% | 官方 `strix-agent` 仅 CLI + MCP server，**无 ACP** | **未接入（待确认）**：不新增 MCP 协议，能否经现有机制产出三类事件待评估（§8.11） |
| 6 | DeepSeek Harness | 459B | **81.8%** | `dsh acp`（厂商官方 `@deepseek-ai/dsh` 0.3.0-rc.4 内置） | **已打通**：同上扩展 `deepseek_harness`；`agenthub-connect -agent-kind deepseek_harness dsh acp` 经 `session/new` 端到端验证通过 |
| 7 | Codex | 411B | 85.8% | hook `PermissionRequest`；ACP 官方目录登记 `codex-acp`（`agentclientprotocol/codex-acp`） | **已接入**：`cmd/hub-hook/install.go:16-35`，沿用现有链路 |

- **覆盖口径**：名单 7 个中已打通 5 个（Hermes、Claude Code、Kilo Code、DeepSeek Harness、Codex），按上述累计占比列差值合计 **59.0%**；pi（20.8%）与 Strix（6.0%）因无官方 ACP 路径暂未接入，全部接入才达 85.8%。故"80% 使用量"目标目前**未达成**，缺口与原因见 §8.11。
- **OpenCode**：不在本 Top 7 内但**已接入**（`acp_kinds.go:12,18`），保留现状，不因榜单调整而移除。
- **与 §3.5 的关系**：名单内 7 个可作为预置配置写入同一配置表（§3.5.2），仍遵循"添加/启用/停用/删除"与 token 鉴权；§3.5 的配置口子继续服务名单外 Agent，不写死为这 7 个，也不做自动发现或进程接管。

#### 3.6.2 关于"是否还有其他介入方式"的核对结论

外部 Agent 确实提供了超出本项目现有 3 种（ACP connector / hook / daemon adapter 底座）的介入方式，见 [Hermes Programmatic Integration](https://hermesagent.com/docs/developer-guide/programmatic-integration)：

| 介入方式 | 代表 Agent | 本项目是否新增 |
|---|---|---|
| ACP（原生子命令或官方目录登记 adapter 包） | Hermes、Kilo Code、DeepSeek Harness、Claude Code、Codex | **否**，复用 `acp-connector` |
| 工具调用 hook | Claude Code、Codex | **否**，复用 `POST /api/hook/intake` |
| TUI gateway JSON-RPC（stdio/WebSocket） | Hermes | **否**，Top 7 中已有 ACP 覆盖，不新增 |
| OpenAI-compatible HTTP + SSE API server | Hermes | **否**，同上 |
| RPC mode / JSON event stream | pi | **待确认**（§8.11）：官方 `--mode rpc` 非 ACP；第三方 `pi-acp` 按安全约束不采用 |
| MCP server | Strix（及部分 Agent 的工具面） | **待确认**（§8.11）：仅当 Strix 接入评估需要时再决定是否新增 |
| 插件 hooks（agent 内嵌扩展） | DeepSeek Harness、pi | **否**（DeepSeek Harness 已用官方 `dsh acp`）；pi 待确认 |

结论：**不按协议种类逐个建适配器**，而是按 §3.2-3.4 的三类事件规范化接入；Top 7 中 5 个已由现有两种机制覆盖，剩余 pi 与 Strix 待官方路径评估后再定。

---

## 4. 电脑端 → AgentTarmac → 手机 APP 的提醒 / 操作闭环

### 4.1 提醒闭环（事件 → 推送 → 手机通知）

```
[配置前置 · 本地 Agent 配置接入]
  - 预置优先名单（§3.6）+ 设置页添加名单外 Agent（§3.5）→ 落配置表 → 启用时 Bridge.Register 注册 adapter
  - 该 Agent 用 acp-connector 或 hook 方式把事件送进来（映射见 §3.5.4、§3.6.1）

[电脑端 Agent 会话]
  ├─ 审批：hook POST /api/hook/intake 或 ACP session/request_permission
  ├─ 澄清：session/update(status=awaiting_input) 或新增 ask_user（待确认）
  └─ 会话结束：session/update(status=completed|failed|closed)
        ↓
[AgentTarmac daemon]
  - adapter 规范化 → bridge 广播（event 类型 + payload）
  - 持久化 permission_requests / session 状态（已有）
        ↓
[控制台 WebView] index.html 收到 WS 事件
  - permission_request → AgentHubBridge.notifyApproval（已有）
  - clarification_request → 新增 AgentHubBridge.notifyClarification
  - session/update 终态 → 新增 AgentHubBridge.notifySessionEnd
        ↓
[AgentTarmac 手机 APP]
  - ApprovalNotifier（现有）→ heads-up 通知
  - 新增 notification 类型：澄清 / 会话结束
  - 点击通知 → 直达对应卡片（放行台 / 澄清卡片 / 会话结果）
```

### 4.2 操作闭环（手机 → AgentTarmac → 推动任务执行）

| 事件 | 手机操作 | 回传路径 | 推动执行的方式 |
|---|---|---|---|
| 审批 | 放行 / 拒绝 | `POST /api/permission-requests/{id}/decision`（`server.go:334`）→ `ResolvePermission`（`adapter.go:1081-1120`）→ 内存 waiter 或 connector 回传 → agent 继续 | 判决解除 gate，agent 继续执行（现有闭环） |
| 澄清 | 填写回答并提交 | 新增 `POST /api/clarifications/{id}/answer` → 复用回传通道（与审批同构）→ agent 拿到回答 | 回答解除等待，会话继续（agent 侧能力待确认） |
| 会话结束 | 查看结果摘要 | 无写操作（只读提醒） | 不推动执行（会话已结束） |

### 4.3 判决回传的边界（不重做审批，只处理缺口）

- 现状：daemon 重启后 pending 从 SQLite 恢复（`adapter.go:1091-1119`），但回传只靠内存 waiters / 在线 connector；重启后二者皆失，判决落库成功却送不到原进程。
- 本 PRD 处理：在手机操作成功后，若回传通道不可用，手机端与卡片明确提示「判决已记录，但原进程已断开，可能无法生效」；彻底修复（waiters 持久化 / hook 改长轮询）列为**后续新增需求**，不在本 PRD 实现。

---

## 5. 异常 / 超时 / 重启

| 场景 | 现状 | 本 PRD 处理 |
|---|---|---|
| 审批超时 | `IntakeTimeout = 10min`（`adapter.go:204`），超时 fail-closed 拒绝（`adapter.go:312-336`） | 手机通知随卡片移除而取消；超时后卡片显示「已超时拒绝」，不改超时值 |
| connector 断连 | `handlePermissionResolved` 找不到 receiver 直接 `return nil`（`connector.go:727-733`） | 手机提示「判决未送达原 agent（连接已断开）」，不回滚落库 |
| daemon 重启 | pending 从 DB 恢复，回传通道丢失（§4.3） | 手机提示可能未生效；不伪造送达 |
| 手机离线 / APP 未授权通知 | `POST_NOTIFICATIONS` 未授权时静默丢弃（真机已验证前置条件） | 提示用户授权；APP 回前台时通过 `__agenthubWake()` 重连补拉未读事件（现有机制，见 `docs/solution-design-phone-pairing.md:150`） |
| 事件重复 / 回放 | 前端 `resolvedIds` 去重（`index.html:3505-3512`） | 手机通知按 requestId 去重，避免重复提醒 |
| 配置写入失败 / kind 冲突 | 新增接口无现存实现（§3.5.1） | 写接口返回明确错误码，前端展示具体原因；不改注册表、不广播成功事件 |
| 配置停用 / 删除后仍有在途事件 | 无现存机制 | 停用/删除只影响"新事件是否被感知"；已广播的在途事件按现有链路走完，不追溯撤回 |
| 新 Agent 无法产出三类事件 | 现有 hook 仅覆盖审批（§3.5.4） | 允许保存但标 `status=unverified`；设置页提示该类提醒不生效，不伪造事件 |

---

## 6. 权限与安全

1. **最小信息**：手机通知正文只含摘要（工具名 / 状态 / 风险 / session 短 id），**不含命令全文、参数或输出**（沿用 `labelSnippet` 的安全口径，`server.go:266-269`）。
2. **操作鉴权**：手机所有写操作（放行/拒绝、澄清回答）沿用现有 console token + 幂等键（`server.go:334` 的 `s.auth(s.idempotent(...))`），不新增免鉴权入口。
3. **通知授权**：APP 弹 heads-up 通知前需 `POST_NOTIFICATIONS` 运行时授权；未授权则引导到系统设置，不降级为静默。
4. **配对隔离**：手机只能收到已配对 daemon 的事件；配对/token 机制不变（`docs/solution-design-phone-pairing.md`）。
5. **fail-closed 不变**：审批超时或通道不可用一律拒绝，不因"手机提醒到了"而放宽。
6. **配置写入鉴权**：新增的 Agent 配置增删改接口沿用 `s.auth` 控制台 token 鉴权（与 `server.go:345` 等一致），不新增免鉴权入口；`connectCommand` 仅保存用户填写的字符串，不回显执行结果到手机通知。
7. **配置最小化**：配置表只存"接入与感知"所需字段（§3.5.2），不存 agent 的命令输出、会话内容或凭据明文；token 沿用现有 `$AGENTHUB_TOKEN` 机制（`main.go:38`），不在配置中重复保存。

---

## 7. 验收标准（逐条覆盖需求）

> 每条均为可独立验收的用例；编号对应需求原文的要求。

| # | 覆盖要求 | 验收用例 | 通过标准 |
|---|---|---|---|
| 1 | **只做提示功能** | 按本 PRD 实现后审查改动范围 | 无会话管理治理、无进程接管、无 continue/terminal 控制代码；改动仅限"事件感知 + 推送 + 手机操作"链路 |
| 2 | **感知所有 Agent 会话** | 分别用 Claude Code / Codex / OpenCode / Hermes 各起一个**非 AgentTarmac 发起**的会话，触发任一事件 | 4 种会话的事件均进入 AgentTarmac（bridge 广播可见）；提示逻辑不因 agent_kind 不同而失效 |
| 3 | **三类触发** | 分别构造：① 工具调用审批 ② 会话进入 `awaiting_input`（或 `ask_user`）③ 会话 `completed`/`failed`/`closed` | 三类事件各自产生对应提醒；审批=待放行、澄清=需要澄清、结束=会话结束 |
| 4 | **触发到项目** | 抓 daemon 侧 WS/事件流 | 三类事件均出现在 AgentTarmac 的事件流中（有 event 类型 + payload），可被控制台与手机消费 |
| 5 | **推送手机 APP** | 在配对后的手机上观察 | 每类事件手机收到对应 heads-up 通知；点击通知直达对应卡片；通知正文无命令全文 |
| 6 | **手机操作推动任务执行** | 手机上：① 点放行 ② 提交澄清回答 | ① agent 收到判决继续执行（在线场景）② 会话拿到回答后继续（agent 侧支持时）；操作失败有明确提示 |
| 7 | **其余功能去掉** | 对照 §1.3 非目标逐条核对 | 无全流程管理、无进程接管、无续跑/终止控制；澄清 agent 侧协议扩展未实现（仅最小设计） |
| 8 | **80% 名单优先支持 + 配置口子接入其他 Agent** | ① 按 §3.6.1 核对 Top 7 名单与各自**官方**接入方式；② 以名单内新 Agent（`kilo_code` / `deepseek_harness` 经 `acp-connector`）添加 → 启用 → 触发任一事件；③ 再分别停用、删除 | ① Top 7 在设置页可见且标注各自接入方式（pi/Strix 按 §8.11 明确标注待确认，不伪造已支持）；② 新增后 `GET /api/agents` 出现该 kind，事件进入 AgentTarmac 事件流并推送手机（映射见 §3.5.4、§3.6.1）；③ 停用后该 kind 不再进提示链路；④ 删除后从列表移除；⑤ kind 空/重复/枚举非法被拒并有明确文案；⑥ 全程无自动发现、无进程启动/停止 |

### 7.1 补充说明

- 验收 #2 的"非 AgentTarmac 发起"是核心：必须以 hook 上报 / connector 接入的 attached 会话验证，不能以 `task-*` 托管会话替代。
- 验收 #6 的"推动执行"在**在线 connector / hook 阻塞请求**场景下可完整验证；daemon 重启后的缺口按 §4.3 只验证"提示到位"，不强求送达。
- 验收 #3 的"需要澄清"若路径一（复用 `awaiting_input`）经抓帧确认可行，则无需 agent 侧改造即可验收；若不可行，则按路径二列为前置条件，验收改为"设计评审通过 + 前置条件登记"。
- 验收 #8 的"名单内新 Agent"已用厂商官方 CLI 实测打通：`agenthub-connect -agent-kind kilo_code kilo acp` 与 `-agent-kind deepseek_harness dsh acp`，经 `POST /api/agent-requests`（`session/new`）确认 `task finished` 与 `/api/sessions` 出现对应 `agentKind` 的 attached 会话；重点是验证"配置→注册→事件→提醒"链路通用。pi 与 Strix 在官方路径评估（§8.11）完成前不作为已支持项验收，也不引入第三方开源 adapter。

---

## 8. 待确认（评审时拍板）

1. `session/update(status=awaiting_input)` 是否真由 agent"提问"时发出——决定澄清走路径一还是路径二（§3.3）。
2. 会话 `completed` / `closed` 是否要进入手机提醒——目前仅 `failed` 有服务端推送，需确认用户是否要"完成"也提醒（§3.4）。
3. 澄清回答的回传通道能否完全复用审批的 `ResolvePermission` 机制——需确认协议同构性（§4.2）。
4. 手机 APP 新增两类通知（澄清 / 结束）的渠道与点击路由是否复用 `ApprovalNotifier` 还是新建 Notifier（§4.1）。
5. Web Push（`server.go:233-244`）与手机 heads-up（JS Bridge）是否双通道并存，还是手机端只走 Bridge——需确认以避免重复提醒。
6. **配置入口/字段**：设置页"本地 Agent 接入"分区的具体字段（`attachMode` 默认值、`connectCommand`/`hookEvent` 是否必填、`status=unverified` 是否允许保存）——现有代码无对应实现，§3.5.2 均为建议，需评审拍板。
7. **配置持久化**：新增配置表的表结构、迁移脚本（`internal/acpclient/migrate_init.sql`）与保留期关系——当前无此表，需确认落库方案。
8. **hook 方式的三类覆盖**：现有 hook 仅覆盖审批（`cmd/hub-hook/install.go:19-34`），新 Agent 的澄清/结束事件来源未定义——需确认是否限制"hook 方式只提示审批"，还是为 hook 增加会话状态上报（后者属新增设计）。
9. **桌面壳常驻**：新增 Agent 是否纳入桌面壳自动常驻 connector（`docs/desktop.md:30` 目前仅 opencode/hermes），还是由用户自行保持在线——需确认。
10. **magpie 接入协议**：用户背景提到 magpie 上的 Agent 后续会接入，但代码里 magpie 仅为 QA 模型路由上游（`qa/scripts/qa_cli_integrate.py:6`），无注册接口——需确认其接入形态（ACP / hook / 私有协议）后再决定是否需要新 adapter，本 PRD 不预设。
11. **§3.6 名单剩余未接入项（pi、Strix）的官方接入路径**：已按"仅用官方路径、避免第三方开源项目后门/数据泄露"的约束核对并打通 Kilo Code（`kilo acp`，`@kilocode/cli` 7.10.0 厂商官方）与 DeepSeek Harness（`dsh acp`，`@deepseek-ai/dsh` 0.3.0-rc.4 厂商官方），两者已加入 daemon kind 白名单并经 `session/new` 端到端验证。剩余两项：pi 官方仅 `--mode rpc` 非 ACP，ACP 官方目录登记的 `pi-acp` 属第三方个人仓库（`svkozak/pi-acp`），按约束不采用；Strix 官方 `strix-agent` 仅 CLI + MCP server，无 ACP。需评审决定是否新增 rpc/MCP 桥接（属新增协议，不在本 PRD 范围），未定前这 2 项保持"待确认/未接入"，80% 覆盖目标存在缺口（已打通 5/7 ≈ 59.0% 累计占比）。
