# Solution Design · 控制台体验优化实施（PRD 10 条 + Android 瘦客户端）

- 日期：2026-12-21
- 基线：`b41449f`（master，工作区含未跟踪 PRD 与 qa/）
- 目标：goal-698b495e-dd89-4cab-8ad8-8ede4deefbba
- 流程：vibe-dev-pipeline（Gate1 边界 → Gate2 本文档 → Build → Gate3 冻结 → Self-test → Verify）
- 状态：**v0（Gate2 初版，证据待回填）**

---

## 1. Gate-1 已确认边界

- 范围：PRD `docs/PRD-console-ux-optimization.md` 全部 10 条（P0×3 / P1×5 / P2×2），含 DB 迁移；§6.1 的 N-1..N-5 为「新增」不实施。
- 手机交付（用户指令 + Gate1 卡片）：**APK = 瘦客户端**（WebView 壳指向 PC daemon，不内嵌服务端）。仓库原无 Android 工程 → `android/` 目录为**新增交付物**，标注为「新增」，不计入 PRD 10 条的「优化」。
- 连接方式：**adb reverse tcp:8799**（已在 WiFi TLS 通道实测可用，冒烟见 decision-log）。daemon 保持默认回环绑定 `127.0.0.1:8799`，无任何绑定/授权变更。
- 角色隔离：③ Build = lead 实例（本会话）；④ Self-test = 委派另一模型实例（agent_route 选型），report-only；⑤ 点测证据 = DOM/截图落盘。

## 2. 总体技术决策

| # | 决策 | 内容 | 依据 |
|---|---|---|---|
| D1 | DB 迁移机制 | 沿用 `internal/acpclient/db_init.go` 的 `registeredMigrations` 有序表（0001–0009 已存在，`migrations` 表跟踪幂等），P0-1 追加 `0010_permission_request_context`（ALTER TABLE ADD COLUMN，向后兼容） | grep 实证 db_init.go:20-104 |
| D2 | 认证轮转宽限 | `console_auth.go:162` 轮转即删旧 token → 改为轮转后旧 token 保留 60s 宽限（服务端内存 `grace` 集），P0-3 验收第 4 条依赖此 | console_auth.go 全文已读 |
| D3 | 事件分页 | `/api/events` 已有 `before` 游标（console.go:93），P0-2/P1-5 复用该游标协议，新增 `session` 过滤参数而非新端点 | PRD 附录 A |
| D4 | 前端改造约束 | `internal/server/web/index.html` 为单文件控制台（2975 行），全部前端改动在该文件内，不引入构建链 | PRD §1 |
| D5 | 测试基建 | 复用 `qa/vibe-trial/shims-src/`（确定性假 agent，prompt 标记 `[highrisk]/[hold]/[perm]/[fail]/[hang]`）+ `qa/scripts/*.py`；隔离 daemon `127.0.0.1:18899` + 独立数据目录 | VIBE-TRIAL.md |
| D6 | Android 构建 | 命令行链路：Java 21（已有）+ Gradle 8.6（已有）+ AGP 8.4.0 + Android SDK（**待装**：cmdline-tools → platform → build-tools 到 `D:\DevTools\Android\Sdk`）；dl.google.com 不可达时退腾讯镜像 | Gate1 环境自查 |
| D7 | WebView 明文回环 | Android 9+ 默认禁明文 → networkSecurityConfig 仅放行 `127.0.0.1` 明文（reverse 链路为 http://127.0.0.1:8799），不开全局 cleartext | Phase A 设计 |

## 3. 阶段计划与交付物

| 阶段 | 内容 | 交付物 | 门禁 |
|---|---|---|---|
| A | SDK 安装 + `android/` 瘦客户端工程（WebView、back 键、明文回环配置、图标）+ 命令行构建 debug APK + WiFi adb 安装 OPPO PKB110 + reverse 冒烟（手机看到现版控制台登录页） | 可安装 APK + 手机截图证据 | 手机显示登录页 = Phase A 完成 |
| R1 | P0-1（迁移 0010 + DTO 统一 + capabilities 服务端计算 + 只读卡片）、P0-2（全量渲染 + 按钮状态机 + 计数/导出口径 + 清空回最新）、P0-3（localStorage + BroadcastChannel leader + 握手接管 + 60s 宽限 + 恢复指引） | go test 通过 + 切片提交 | 每条 PRD 验收逐条核对 |
| R2 | P1-4（状态词典）、P1-5（会话事件游标 + 工具入参展开）、P1-6（capabilities 驱动按钮 + 终端错误帧 + 重试） | 同上 | 同上 |
| R3 | P1-7（通知三态真实 + 点击路由）、P1-8（删除撤销 + 幂等键 + 连点锁）、P2-9（hash 路由 + 增量渲染 + 磁贴/快捷键文案）、P2-10（字段级校验 + 可执行指引 + 错误码 i18n） | 同上 | 同上 |
| Verify | PC 全量 10 条手点 + 手机真机点测（raw adb uiautomator/screencap） | 实测结果回填本文档 §6 | 全部验收用例通过 |

提交策略：每阶段 ≥1 个原子提交（git-workflow-and-versioning），R1..R3 内 P0-1/P0-2/P0-3 等独立成 commit。

## 4. 关键实现要点（按 PRD 条目）

- **P0-1**：迁移 `0010` 给 `permission_requests` 加 `command TEXT DEFAULT '' / main_arg TEXT DEFAULT '' / options_json TEXT / question TEXT / task_prompt TEXT / recent_messages_json TEXT / session_title TEXT / session_cwd TEXT`；`ResolvePermission` 落库时同写这些字段；`GET /api/permission-requests` 返回与 WS 事件同一 DTO（服务端计算 `capabilities.deducible`：完整 command 存在 → true）；前端 `refreshPending`(:1206)/DB 合并(:2871) 两处硬编码删除，`deducible=false` 渲染「信息不完整 · 仅可查看」。验收 = PRD §4/P0-1 第 1–4 条。
- **P0-2**：`renderTimeline`(:1934) 去 `slice(-300)`，全量渲染已加载集 + `content-visibility:auto` 分片；按钮三态（加载历史→加载更多→已全部加载/禁用）；计数文案「已载入 N 条（上限 2000）」；导出 toast/文件名带 N；新增「清空并回到最新」。验收 = PRD §4/P0-2 第 1–4 条。
- **P0-3**：token 迁 `localStorage`（同源会话级语义不变）+ `BroadcastChannel("agenthub")`；leader 选举（租约 + 心跳，唯一续期者）；新标签广播 `token-request` 握手接管；服务端轮转宽限 60s（D2）；登录页可执行恢复指引 +「刷新页面」按钮。验收 = PRD §4/P0-3 第 1–4 条（轮转周期用缩短 TTL 测试开关验证）。
- **P1-4**：`mapTaskState`(:1575) 补 `queued`；建立状态词典表（queued/running/waiting_approval/finished/failed/cancelled/dead/awaiting_input，zh/EN/JA）；`mapState`(:1485) 补 `awaiting_input`；筛选直接用后端原始 state 值。验收 = PRD §4/P1-4 第 1–4 条。
- **P1-5**：`/api/events` 增 `session` 参数；详情「加载更早」游标翻页 +「已到会话起点」终态；工具轨迹行点击展开完整 `raw_input`（格式化 JSON + 复制）；气泡去 220px 内滚；顶部「已加载 X（/ 共 Y，缺失则省略）」。验收 = PRD §4/P1-5 第 1–4 条。
- **P1-6**：`GET /api/sessions` 每行带 `capabilities:{continue,fork,terminal,reason}`（fork 会话三项全 false）；终端文案改「打开内嵌终端」；WS Upgrade 成功后服务端先发 `{type:"ready"|"error",reason}`；「重新连接」+「返回会话」；连接状态文案三态。验收 = PRD §4/P1-6 第 1–4 条。
- **P1-7**：SW 注册/subscribe/服务端登记三步分别记录，全成才显示「已订阅」，部分失败显示断点 + 重试；通知点击按事件类型路由（desk 选中卡片 / tasks 高亮行 / sessions 展开 / stream 过滤），目标缺失 toast 说明。验收 = PRD §4/P1-7 第 1–4 条。
- **P1-8**：删除规则/记忆 = 确认弹窗（含对象摘要）+ 5s 撤销条（同 id + Idempotency-Key 重建）；fork/continue/dispatch 带幂等键，`idempotent` 中间件覆盖面补全；进行中按钮禁用 + spinner；删除写入 ui_events 留痕。验收 = PRD §4/P1-8 第 1–4 条。
- **P2-9**：`location.hash` 记 `#view/选中id`，启动恢复；渲染分域 dirty 标记，放行台卡片不整块重建、保焦点/滚动；去 30s 全量重绘；磁贴改名「已接入 Agent 类型」「已载入事件」；快捷键提示改「↑/k 上一条、↓/j 下一条」。验收 = PRD §4/P2-9 第 1–4 条。
- **P2-10**：派发表单逐字段校验 + focus/aria-invalid；webhook 错误指引改为启动参数文案（不新增设置页）；后端 409/400 加 `code` 字段，前端按 code 三语映射。验收 = PRD §4/P2-10 第 1–4 条。

## 5. 风险与回退

| 风险 | 概率 | 缓解/回退 |
|---|---|---|
| dl.google.com 不可达（SDK 下载失败） | 中 | 腾讯镜像 mirrors.cloud.tencent.com/AndroidSDK 手动摆放目录；再不行 Gradle 依赖走阿里 maven 镜像 |
| AGP 8.4 + Gradle 8.6 + JDK 21 组合告警 | 低 | 组合为官方支持矩阵内；失败降 AGP 8.2.2 |
| adb reverse 断连（手机息屏/重连） | 中 | 冒烟脚本一键重建 reverse；Self-test 前置检查 `adb reverse --list` |
| index.html 单文件改动回归面大 | 中 | 每条独立 commit + `go test ./...` + 现版行为截图留底（qa 归档） |
| 迁移对旧库不兼容 | 低 | 仅 ADD COLUMN + DEFAULT，migrations 表幂等；回退 = 删除 0010 记录重开 |
| modernc.org/sqlite ALTER TABLE 语法差异 | 低 | 0002-0009 已有同模式先例，直接复用写法 |

## 6. 证据回填区（Gate3 冻结前由 Build 填写；Verify 补实测）

- Phase A：
  - SDK：本机既有 `D:\DevTools\AndroidSdk`（platforms android-35/36 完整，android-34 为空壳 → compileSdk=35；build-tools 34/35.0.0）+ Gradle 8.6 + JDK 21（D:\DevTools\Java\jdk-21），`--offline` 走 gradle-home 缓存 AGP 8.2.2 构建，零网络下载。
  - 工程：`android/`（settings.gradle.kts + app/build.gradle.kts，AGP 8.2.2，minSdk 26 / targetSdk 35，零 AndroidX 依赖；MainActivity.java 全屏 WebView + localStorage(DOM storage) + 返回键 goBack + onSaveInstanceState；network_security_config 仅放开 127.0.0.1/localhost 明文）。
  - APK：`android/app/build/outputs/apk/debug/app-debug.apk`（约 10.6 KB）。
  - 安装：OPPO PKB110（`adb-5HCIT48PHU498T55-OKVLFQ._adb-tls-connect._tcp`，WiFi TLS adb）`adb install -r` → `Success`（首次 Failure [-99] 为手机端安装确认弹窗未按，人工确认后重装成功）。
  - 冒烟：`adb reverse tcp:8799 tcp:8799` + monkey 启动 → 手机显示现版控制台登录页（「本地控制台登录」弹层 + 顶部磁贴「已接入 Agent 类型 / 已载入事件·环形缓冲上限 2000 条，不含历史」，即 P2-9 ④ 新文案已在真机生效）。
  - 截图：`qa/e2e/.tmp/phasea/login-page.png`（1256×2760）。
  - Phase A+ 追加（用户反馈 2026-12-21）：品牌统一改「AgentTarmac」（Web 标题/左上角 brand/通知文案 + APK app_name）；瘦客户端「打开即自动进入」——首次原生弹框或 `am start --es bootstrap_code` 注入一次性引导码（存应用私有 prefs，不走剪贴板），页面加载后轮询登录层自动填码提交（弹层出现时机在 WS unauthorized 之后，单次 onPageFinished 会抢跑 → 轮询 20 次 ×1s），换得的长期 token 存 WebView localStorage，之后每次启动直接进入；引导码烧毁后若自动登录失败（#authError 有字）才清码弹框。证据：`qa/e2e/.tmp/phasea/auto-enter.png`（首次自动进入，AgentTarmac 品牌）、`auto-enter-relaunch.png`（引导码已烧毁、无参数二次启动仍直接进入）。
- R1：go test 全绿；提交 bcfa9a6（P0-2 事件流计数口径 + 游标终态）、32a728b（P0-3 localStorage 共享会话 + 轮转宽限）、P0-1 服务端归一化 DTO 已并入早期 P0 切片提交。验收逐条结论见 §6 Verify。
- R2：go test 全绿；提交 2130c8d（P1-4 状态词典/原始值筛选）、5dd3faa（P1-5 会话事件游标 + 工具入参展开）、b34cdde（P1-6 capabilities 驱动按钮 + 终端错误帧/重试）。
- R3：go test 全绿；提交 1e1c756（P1-7 推送三态真实 + 通知点击路由）、c255f3b（P1-8 删除确认/撤销/幂等）、59c1fae（P2-9 hash 路由/增量渲染/磁贴文案）、cd3d306（P2-10 字段级校验/错误码 i18n）。
- Verify（真机侧，2026-12-21，OPPO PKB110，daemon 127.0.0.1:8798 独立验收实例 + `adb reverse tcp:8799 tcp:8798`）：
  - 自动进入三态：错码 `1111-2222` → 仅提交一次，原生弹框「自动登录未成功：invalid bootstrap code…」，不触发服务端 5 次防爆破锁（修复前会循环重试直至「登录尝试过多，请在 863 秒后重试」）→ `qa/e2e/.tmp/verifyphone/badcode2.png`；正确码 `6666-5555` → 自动进入全局态势（`goodcode.png`）；force-stop 后无参数重启 → 直接进入（localStorage 长期 token）。
  - P0-1 放行卡片（假 ACP agent `qa/fake-agent.mjs medium`，注入 `session/prompt` 触发）：完整命令代码块 `cargo build --release`、medium 徽标、会话/路径/查看会话、用户问题、近期会话、权限选项 chips、1-4 决策按钮与决策说明 → `desk-card.png`；点「1 放行一次」→ 服务端 outcome=approved、假 agent 收到 proceed_once、回合 end_turn；随后放行台空态「放行队列已清空 · 新请求会即时出现在这里」+ 待放行徽标归零 → `desk-empty.png`。证据：`qa/e2e/.tmp/verifyphone/desk-card2.png`、`desk-decided.png`。
  - P2-9 磁贴与快捷键文案真机核对（「已接入 Agent 类型 4 · Claude Code · Codex · OpenCode · hermes」「已载入事件·环形缓冲上限 2000 条，不含历史」；放行台提示「↑/k 上一条、↓/j 下一条、1 放行一次、2 会话内放行、3 永久放行、4 拒绝」，与实际按键行为一致）→ `goodcode.png`、`desk-card2.png`。
  - 提交：564b5af（自动进入单次提交修复 + extractJsErr 转义修复）。
  - 范围外发现（不修，记录）：connector WS 重连会重放未确认的 Hub→agent 请求，导致 session/new 重放 409 与 session/prompt 重放产生重复权限请求（连接器日志 `hub registration … 409: session fake-sess-1 already exists` + 第二条 pending pr_4c7148862b0aa1d6）；建议后续给重放加 requestId 去重。
- Verify（PC 侧，2026-12-22 00:00–00:45，Playwright headless chromium，daemon 127.0.0.1:8799 验收实例）：10 条逐条验收 **PASS 6 · PARTIAL 3 · FAIL 0**，另发现 4 个回归缺陷（P0-2 全量终态缺失、P2-9 F5 深链回退 #board、P1-4 状态 pill 语言切换失效、P2-10 对象形态错误占位符），修复于 e6cf24e；01:13 复验 **4/4 PASS**（事件流按钮到达「已全部加载」disabled 终态、#desk/#sessions 深链 reload 后视图+选中恢复、en/ja pill 无中文残留、friendlyError 对象形态输出 JSON）。3 个待确认项：P0-3 轮转 60s 宽限（无 UI 入口构造）、P1-5 多页游标（fake 数据量不足）、P1-6 活体终端连接（fake agent 不支持终端协议，环境限制）。逐条结论与证据截图：`qa/e2e/.tmp/verify/VERIFY-REPORT.md`（.tmp 不入库，见报告「复现与脚本索引」）。
