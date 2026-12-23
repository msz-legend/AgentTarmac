# Vibe-coding 优化项追踪（26 项）

> 来源：2026-12-23 以重度 vibe coding 用户身份试用 AgentHub 后提出的 26 条优化项。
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
| 1 | 拆分 244KB 单文件控制台 + 热更新 | P0 | 待办 | — |
| 2 | 版本号构建注入 + 展示 | P0 | 完成 | internal/buildinfo + /healthz + console BOOT + scripts/dev.ps1 + release.yml；TestHealthzReportsBuildIdentity、buildinfo_test.go |
| 3 | bootstrap code 可复用/落盘（dev） | P0 | 完成 | `-dev` → <data>/bootstrap-code.txt；TestDevModeBootstrapReusable；真机 daemon 连登两次 200 |
| 4 | 统一 dev 脚本入口 | P1 | 完成 | scripts/dev.ps1（build/dev/test/vet/android/e2e/version）；已实跑 version/build |
| 5 | 可配置会话 TTL | P1 | 完成 | `-session-ttl`；实测 2h → BOOT sessionTTL=7200 |
| 6 | Cookie 会话 / CLI 登录 | P1 | 完成 | HttpOnly SameSite=Strict cookie（login/refresh/pair 下发，logout 清除，bearerToken 回退）；TestCookieSessionAuth |
| 7 | OpenAPI 接口描述 | P2 | 待办 | — |
| 8 | 无效 QR 不覆盖好配对 | P0 | 完成 | MainActivity.pendingRollback + failEntry/showRestored + onBoundEntry URL 守卫 + 4xx 也判失败；荣耀真机注入死入口 QR → 弹「已恢复上一份可用配对」→ 回到上一配对 → 冷启动仍落在好配对 |
| 9 | WebView 应用内错误壳 | P0 | 待办 | — |
| 10 | 重连状态可视化 | P1 | 待办 | — |
| 11 | 手动绑定宽容解析 + 字段级校验 | P1 | 待办 | — |
| 12 | 手机端日志导出 | P1 | 待办 | — |
| 13 | 明确的测试入口（intent） | P1 | 待办 | — |
| 14 | pairing secret 加密落盘 | P2 | 已撤销（已实现） | Android `PairingStore.java` 用 Android Keystore AES-GCM 加密 secret；桌面壳 `desktop/main.js` 用 `safeStorage`（Windows DPAPI）；PC 端 `pairing.json` 只存 SHA-256 hash，无可逆明文 |
| 15 | Android debug flavor | P2 | 进行中 | `gradle :app:assembleDebug` 可构建（默认 debug buildType）；debug 专属入口（扫码/手动输入）待 S4 |
| 16 | 空集合形状统一 | P1 | 完成 | /api/tasks 空时返回 []；TestTaskListEmptyIsArray |
| 17 | agents 实例标识真实化 | P1 | 待办 | — |
| 18 | 错误信息带上下文/hint | P1 | 进行中 | 401 带 code+hint（writeErrorH）；控制台本地化展示待 S5 |
| 19 | rebind 幂等保护 | P2 | 完成 | 路由包 idempotent()；TestRebindIdempotent |
| 20 | 控制台紧凑模式 | P2 | 待办 | — |
| 21 | 配对/relay 自动化 E2E | P0 | 待办 | — |
| 22 | TEST_PLAN 自动化标注 | P1 | 待办 | — |
| 23 | 无真机可测的 fake 设备 | P1 | 待办 | — |
| 24 | 清理空 `hooks/` | P2 | 已撤销（观察有误） | `hooks/hub-hook.mjs`、`hooks/codex-hook.mjs` 存在且被文档引用 |
| 25 | 仓库根目录清理 | P0 | 待办 | — |
| 26 | STATUS.md 单一事实源 + PRD 归档 | P1 | 待办 | — |

## 决策日志

```
ts	phase	decision	why	evidence	result
2026-12-23T23:40	baseline	先提交本会话已验证工作为基线	分项提交需要干净工作树	git log -4 (16d4db2..d87ebab)	done
2026-12-23T23:58	S3	#8 由「先探活再写盘」改为「先写盘 + 失败回滚」	探活需要知道入口是否可达但「HTTP 200 却不是控制台页」只有加载后才知道；回滚能覆盖 4xx/不可达/假页面三类失败，且不增加一次额外请求	MainActivity.bindAndLoad/failEntry/checkConsoleVersion	done
2026-12-24T00:05	S3	#14 撤销：加密落盘已存在	手机端 Keystore AES-GCM、桌面端 DPAPI、PC 端仅存 hash，再加密无收益	PairingStore.java、desktop/main.js:139-167	pairing.json 内容为 hash
```
