# Vibe-coding 优化项追踪（26 项）

> 来源：2026-12-23 以重度 vibe coding 用户身份试用 AgentTarmac 后提出的 26 条优化项。
> 目标：全部开发 + 自测。流程：vibe-dev-pipeline（Gate 1 边界与验收 → Gate 2 方案 → 分片构建 → 冻结 → 验证）。

## Gate 1 · 边界与验收

- **范围**：26 项全部；不改产品定位（本地优先、loopback、审批门控）。
- **验收谓词**：每项有可运行的证据（Go 单测 / Android 单测 / Electron 单测 / 脚本化 E2E / 控制台点击截图），`go test ./...`、`gradlew test`、`npm test`（desktop）全绿。
- **假设**：
  - #8「无效 QR 不覆盖好配对」→ 已定：「先写盘、加载失败回滚上一份好配对」（见决策日志）。
  - [假设] #1「控制台拆分」以可维护模块化为目标，不改变功能与单文件部署能力（构建产物仍可 go:embed）。
  - #14 → 已撤销：手机端 Keystore AES-GCM、桌面端 DPAPI 均已存在，PC 端只存 hash（见决策日志）。
- **非目标**：OPPO 设备回归；手机端控制协议变更。

## Gate 2 · 方案要点（各切片）

| 切片 | 内容 | 关键选择 |
|---|---|---|
| S1 daemon API 卫生 | #16 #19 #7 #18 | 空集合一律 `[]`；所有变更型 POST 走 `idempotent()`；错误体带 `code/hint` |
| S2 构建身份与开发体验 | #2 #3 #5 #6 #4 | `internal/buildinfo` + ldflags 注入；`-dev` 模式 bootstrap 可复用并落盘；`-session-ttl` |
| S3 配对健壮性 | #8 #14 | 加载失败回滚上一份好配对（#8）；#14 已存在实现，撤销 |
| S4 手机端 UX | #9 #10 #11 #12 #13 #15 | 应用内错误壳；重连状态；宽容解析 + 字段级报错；日志导出；debug 入口/flavor |
| S5 控制台 UX | #17 #20 #1 | agents 真实身份；紧凑布局；模块化拆分 + 热更新 |
| S6 测试与质量 | #21 #22 #23 #24 | 无真机 E2E；TEST_PLAN 自动化标注；fake 设备；清理空目录 |
| S7 仓库治理与文档 | #25 #26 | 截图归档；STATUS.md 单一事实源；PRD 归档 |

## 状态清单

| # | 优化项 | 优先级 | 状态 | 证据 |
|---|---|---|---|---|
| 1 | 拆分 244KB 单文件控制台 + 热更新 | P0 | 完成 | index.html 31KB（仅标记）+ console.css 21.5KB + console.js 194KB，/console.css //console.js 独立路由带 ETag 304 复用；`-dev` 从磁盘每次读取（no-store）+ /api/dev/assets 哈希轮询自动刷新页面；TestConsoleAssetsServed、TestDevConsoleHotUpdate |
| 2 | 版本号构建注入 + 展示 | P0 | 完成 | internal/buildinfo + /healthz + console BOOT + scripts/dev.ps1 + release.yml；TestHealthzReportsBuildIdentity、buildinfo_test.go |
| 3 | bootstrap code 可复用/落盘（dev） | P0 | 完成 | `-dev` → <data>/bootstrap-code.txt；TestDevModeBootstrapReusable；真机 daemon 连登两次 200 |
| 4 | 统一 dev 脚本入口 | P1 | 完成 | scripts/dev.ps1（build/dev/test/vet/android/e2e/version）；已实跑 version/build |
| 5 | 可配置会话 TTL | P1 | 完成 | `-session-ttl`；实测 2h → BOOT sessionTTL=7200 |
| 6 | Cookie 会话 / CLI 登录 | P1 | 完成 | HttpOnly SameSite=Strict cookie（login/refresh/pair 下发，logout 清除，bearerToken 回退）；TestCookieSessionAuth |
| 7 | OpenAPI 接口描述 | P2 | 完成 | web/openapi.json（OpenAPI 3.1，60 operations/53 paths，由 server.go 路由表生成，scripts/gen-openapi.mjs 可重生成）+ GET /openapi.json（ETag 可复用）；TestOpenAPICoversEveryRoute 反向解析 server.go 校验零漂移 |
| 8 | 无效 QR 不覆盖好配对 | P0 | 完成 | MainActivity.pendingRollback + failEntry/showRestored + onBoundEntry URL 守卫 + 4xx 也判失败；荣耀真机注入死入口 QR → 弹「已恢复上一份可用配对」→ 回到上一配对 → 冷启动仍落在好配对 |
| 9 | WebView 应用内错误壳 | P0 | 完成 | 原生 errorShell 覆盖 WebView（标题/消息/重新扫码/手动输入/导出日志）；真机截图为壳而非 Chromium 错误页 |
| 10 | 重连状态可视化 | P1 | 完成 | 顶部 banner：正在连接 relay/直连、已连接 <version>、回到前台唤醒、连接失败、已恢复上一配对 |
| 11 | 手动绑定宽容解析 + 字段级校验 | P1 | 完成 | PairingText.normalize（BOM/markdown 围栏/引号/前后散文）+ PairingQR 字段级报错（v/hubID/secret/entry/URL 合法性）；PairingTextTest（7 例）；真机注入「散文+缺 secret」「纯 URL」均显示精确原因 |
| 12 | 手机端日志导出 | P1 | 完成 | AppLog 环形缓冲（800 行，含版本/机型头）+ ACTION_SEND 分享；真机弹出分享面板（app=0.2.1-debug） |
| 13 | 明确的测试入口（intent） | P1 | 完成 | `--es debug_action scan|manual|export_logs|state`（另沿用 pairing_json/bootstrap_code）；真机 `state` 返回运行状态对话框；`debug_action` 在 onNewIntent 同样生效 |
| 14 | pairing secret 加密落盘 | P2 | 已撤销（已实现） | Android `PairingStore.java` 用 Android Keystore AES-GCM 加密 secret；桌面壳 `desktop/main.js` 用 `safeStorage`（Windows DPAPI）；PC 端 `pairing.json` 只存 SHA-256 hash，无可逆明文 |
| 15 | Android debug flavor | P2 | 完成 | debug buildType：applicationIdSuffix `.debug` + versionNameSuffix `-debug`（与 release 并存安装）；debug 专属菜单（点/长按 banner：扫码/手动输入/导出日志/运行状态）；真机验证 |
| 16 | 空集合形状统一 | P1 | 完成 | /api/tasks 空时返回 []；TestTaskListEmptyIsArray |
| 17 | agents 实例标识真实化 | P1 | 完成 | bridge.InstanceID（SetPairingStore 注入 hubID）+ agentRef/tool_result/task//api/agents/BOOT/JS INSTANCE 全链路替换硬编码 "hub"；TestInstanceIdentityIsHubID |
| 18 | 错误信息带上下文/hint | P1 | 完成 | 服务端 401 带 code+hint（writeErrorH）；控制台 api() 透传 hint，friendlyError 本地化 auth_missing/auth_invalid/rebound 并对未映射错误附加 hint；node 桩测试 5 例 |
| 19 | rebind 幂等保护 | P2 | 完成 | 路由包 idempotent()；TestRebindIdempotent |
| 20 | 控制台紧凑模式 | P2 | 完成 | 顶栏 ⇕/⇵ 按钮切换 html[data-density=compact]（CSS 覆盖顶栏/侧栏/卡片/行密度）+ localStorage 持久化 + 重启还原；node 桩测试验证默认/切换/持久化/还原（本环境无浏览器工具，未做真实点击） |
| 21 | 配对/relay 自动化 E2E | P0 | 完成 | internal/server/relay_pairing_e2e_test.go：TestRelayPairingEndToEnd（relay httptest + daemon 外拨：扫码→配对→会话→重绑→旧 secret 401 rebound→新 secret），0.10s PASS |
| 22 | TEST_PLAN 自动化标注 | P1 | 完成 | docs/TEST_PLAN.md §9 全量测试清单（38 个 Go 测试文件 + Android JVM 测试）逐行标注 ✅/◐/✗，新增 §9.1 逐节自动化现状表（按 §7 类型列统计）与缺口清单 |
| 23 | 无真机可测的 fake 设备 | P1 | 完成 | qa/fake-phone.mjs：复刻 Android normalize + 字段校验，`pair <hubUrl> <apiToken> [--rebind]` 对活 daemon 实跑通过（配对→agents→重绑→旧 secret 401→新 secret）。首次实跑即抓到 secret 长度不一致（daemon 48 hex vs app 硬编码 64）→ 已修为 32-128 偶数位 hex（PairingText.looksLikeSecret + 单测 8 例），真机 debug 包注入真实 QR 配对成功 |
| 24 | 清理空 `hooks/` | P2 | 已撤销（观察有误） | `hooks/hub-hook.mjs`、`hooks/codex-hook.mjs` 存在且被文档引用 |
| 25 | 仓库根目录清理 | P0 | 完成 | 16 个根目录截图 `git mv` 到 docs/assets/screenshots/，solution-design-phone-pairing.md 13 处引用同步；.gitignore 追加 `/*.png` |
| 26 | STATUS.md 单一事实源 + PRD 归档 | P1 | 完成 | 新建 STATUS.md（状态摘要 + 文档地图 + 常用命令）；PRD 迁 docs/archive/PRD-external-session-governance-v0.4.md，v0.5 与 solution-design 的引用已更新 |

## 决策日志

```
ts	phase	decision	why	evidence	result
2026-12-23T23:40	baseline	先提交本会话已验证工作为基线	分项提交需要干净工作树	git log -4 (16d4db2..d87ebab)	done
2026-12-23T23:58	S3	#8 由「先探活再写盘」改为「先写盘 + 失败回滚」	探活需要知道入口是否可达但「HTTP 200 却不是控制台页」只有加载后才知道；回滚能覆盖 4xx/不可达/假页面三类失败，且不增加一次额外请求	MainActivity.bindAndLoad/failEntry/checkConsoleVersion	done
2026-12-24T00:05	S3	#14 撤销：加密落盘已存在	手机端 Keystore AES-GCM、桌面端 DPAPI、PC 端仅存 hash，再加密无收益	PairingStore.java、desktop/main.js:139-167	pairing.json 内容为 hash
2026-12-24T00:15	S4	#11 归一化与 JSON 解析拆成两个类	JVM 单测没有 org.json 实现（离线缓存缺失），PairingText 无依赖可纯测；字段级校验留在 PairingQR 由真机 intent 注入验证	PairingTextTest 7 例通过；真机截图
2026-12-24T00:19	S4	#15 debug 后缀而非独立 flavor	`applicationIdSuffix=.debug` 已能让 debug 与 release 并存，且不新增 dimension	adb dumpsys 两个包同时存在（真机桌面两个图标）
2026-12-24T00:56	S6	#23 发现 secret 长度不一致：app 硬编码 64 hex，daemon 实发 48 hex	daemon 是 secret 的唯一签发者（randomHex(24)），app 只该做形状校验；钉死长度会让合法 QR 被拒	PairingText.looksLikeSecret + PairingTextTest 8 例；真机 debug 包注入真实 QR 配对成功	done（32-128 偶数位 hex）
2026-12-24T01:00	S6	N-1（新发现）：绑定 0.0.0.0 时 QR 的 direct 入口是 http://0.0.0.0:port/，手机不可用	direct 来自监听地址而非实际访问地址；控制台用哪个 Host 访问就回写哪个，才与手机可达性一致	internal/server/pairing.go directEntryHint + TestPairingQRRewritesUnspecifiedDirectHost	done
```
