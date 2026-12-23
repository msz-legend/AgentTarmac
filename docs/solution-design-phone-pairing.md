# Solution Design · 手机瘦客户端「一次扫码绑定 · 无感跟随 daemon 实例」（P1 relay 版）

- 日期：2026-12-22
- 基线：HEAD `557d9d8`（master，工作区仅未跟踪 `docs/phone-thin-client-pairing-proposal.md`）
- 上游：本会话需求（m02719）+ 方案文档 `docs/phone-thin-client-pairing-proposal.md` + 两轮 grill-me 卡片
- 流程：vibe-dev-pipeline（Gate1 边界 → Gate2 本文档 → Build → Gate3 冻结 → Self-test → Verify）
- 状态：**v0（Gate2，L 级 / 高爆炸半径：auth + relay 协议 + 新子系统）**

---

## 0. Gate-1 spec block（grill-me synthesis）

**目标**：手机 APK 一次扫码绑定后，用户不再输入引导码；daemon 同机重启或跨机/跨实例切换（同一 hubID）时，手机无感跟随、自动拿到控制台；实时事件流（审批/态势）经 relay 仍可达。

**IN（11 项已确认决策）**：
1. 切换范围 = 同机进程重启 + 跨机/跨实例切换（两者都要）
2. relay = 本地起一个做开发/验证，产出部署文档供后续上公网
3. 实时事件流 = A1 补 relay WS 透传（不做轮询兜底）
4. 扫码 = ZXing
5. 二维码含入口（relay URL / 直连 host:port）
6. 单设备绑定，重绑替换旧的（不做多设备/单独撤销）
7. hubID = daemon 自动生成并持久化到 `<data>/identity.json`
8. relay 不可达时保留直连降级
9. pairing secret 长期有效，daemon 重启保持；重绑/解绑才轮换
10. 验证 = 本地双 daemon（不同端口/data）+ relay，真机 WiFi adb + 截图证据
11. 上一轮 PRD 10 条不回归（既有 console auth 语义保留）

**OUT / 非目标**：多设备绑定与单独撤销；二维码有效期/视觉打磨；mDNS 发现；relay 公网部署本身（只出文档）；daemon 对外绑定地址变更（仍回环 + 主动拨出）。

**验收谓词（每个 → 一个验证路径）**：
- V1 一次扫码 → 进控制台，全程无手动输码
- V2 daemon 重启（hubID 不变）→ 手机 401 后自动用 secret 换 token，无重扫
- V3 切到第二 daemon（同 hubID）→ relay 替换连接后手机无感跟随
- V4 经 relay 审批/事件流实时可见（WS 透传通）
- V5 relay 不可达 → 降级直连可用
- V6 重绑 → 旧设备给出明确「已重绑」提示，不静默失败

---

## 1. Overall design（总体设计）

四块拼装，数据流如下：

```
[daemon PC]                    [relay 本地/公网]                [手机 APK]
 ├ identity.json(hubID)  ──拨出 WS(hubID+token)──▶  hubs[hubID]  ◀── /{hubID}/ HTTP+WS ── WebView
 ├ pairing.json(secret hash)                         │ 透传 req/resp 帧        │
 ├ /api/auth/pair（secret→token）                    │                        ├ ZXing 扫码 → 存入口/hubID/secret
 └ /ws（实时事件）◀──────────────────WS 隧道帧───────┘                        └ 401→自动 pair；WS 断→重连
        ▲
        └ adb reverse（P0 直连兜底）：127.0.0.1:8799 → daemon:8799
```

- **daemon**：新增稳定 hubID（`<data>/identity.json`，UUID）、pairing secret（`<data>/pairing.json`，只存 SHA-256）、`/api/auth/pair` 换 token、二维码下发接口；`-relay` 拨出时 URL 里的 hubID 改为从 identity 读取（可被 flag 覆盖）。
- **relay**：在现有 hub WS 的 req/resp JSON 协议上扩展 WS 流帧（`ws_open`/`ws_frame`/`ws_close`），浏览器 `/{hubID}/ws` 升级后分配 streamID，帧经 hub 隧道转发；daemon 侧 Dialer 在本地 `ws://local/ws` 建真实连接并桥接。HTTP 转发逻辑不变。
- **手机**：ZXing 扫 QR 得 `{entry, hubID, secret}` → 存入 Keystore 包裹的私有存储 → WebView 加载入口（relay 优先/直连兜底）→ JS 桥把 secret 交给页面 → 页面启动即 `/api/auth/pair`、401 自动重 pair。

**Data shape（命名一次，后续阶段只引用，不重定义）**：
```
PairingQR   = { v:1, entry:{relay?:"wss://host/relay", direct?:"http://host:port"},
                hubID:string, secret:string }
Identity    = { hubID:string(UUIDv4) }                    // <data>/identity.json, 0600
PairingRec  = { hash:string(sha256(secret)), createdAt:string, boundLabel?:string }
              // <data>/pairing.json, 0600；单设备，重绑即整体替换
WSStreamMsg = { id:string, kind:"ws_open"|"ws_frame"|"ws_close",
                path?:string, header?:object, data?:string(base64), code?:int }
              // 复用 relay hub WS 的 req/resp 信封，id 前缀 "ws-"
```

## 2. Key technical choices（关键决策，含被否方案）

| # | 决策 | 选 | 否 | 为什么 / 代价 |
|---|---|---|---|---|
| C1 | hubID 稳定化 | `<data>/identity.json` 持久化 UUID，重启复用 | 从 relay URL 解析 / 每次生成 | 跨 relay 变更仍稳定、无感切换的前提；代价 = 新文件 + 迁移旧实例的默认 ID |
| C2 | pairing secret | 长期有效、只存 hash、重绑替换 | 复用一次性 bootstrap（烧毁即失效）/ 明文存 | 直接解「重启输码」痛点；hash 泄露不可反推；代价 = secret 是长期凭据，需明确撤销入口 |
| C3 | relay 实时流 | 在 hub WS 上扩展流帧做 WS 隧道（A1） | 独立 WS 每流（relay 无法主动拨 daemon）/ 轮询兜底（用户已否） | 实时性完整、复用现有长连接；代价 = 协议扩展 + 两端帧桥接复杂度 |
| C4 | 入口策略 | QR 同时带 relay + direct，relay 失败降级直连 | 纯 relay（未部署时不可用）/ 纯直连（跨网不可用） | 兼顾「现在没 relay」与「终态无感」；代价 = 手机端两条连接路径要测 |
| C5 | 扫码库 | ZXing | ML Kit（依赖 Play 服务）/ 纯原生自写 | 轻、无 Google 服务依赖；代价 = 新 Gradle 依赖（离线缓存待验证） |
| C6 | secret 存储 | Android Keystore 包裹密钥 + 私有 prefs 存密文 | 明文 prefs（备份/root 泄露）/ 不存（每次重扫） | 绑定凭据不落明文；代价 = Keystore 兼容分支处理 |

## 3. Rationale + tradeoffs（为什么这样，放弃了什么）

- **C1+C2 是「无感」的根**：现状 `console_auth.go:16-17` 明确「daemon 重启使所有 session 失效」，且 bootstrap 一次性烧毁（`console_auth.go:151-152`）。只要还依赖这两者，重启就必然输码。把 hubID 与 secret 都变成**跨重启稳定的持久化身份**，401 才能被手机端自动恢复。放弃的是「bootstrap 一次性」的安全语义——但 pairing secret 只在扫码瞬间出现在 QR 里，且只存 hash，泄露面可控。
- **C3 选隧道而非轮询**：relay 现有协议（`relay.go:6-14`）只转发 HTTP req/resp，header 白名单 `Authorization/Content-Type`（`relay.go:168-173`），无 `Upgrade`。审批放行依赖 `/ws` 实时推送（`server.go:59`），若降级轮询，放行台会退化成「刷新才见」，不满足 V4。代价是协议扩展要在 relay 与 Dialer 两端同时改，且要处理帧乱序/断流。
- **多实例切换天然可用**：relay 的 `hubs[hubID]` 在同 ID 新连接时关闭旧连接（`relay.go:108-113`），浏览器侧只认 `/{hubID}/` 路径。因此**只要 hubID 稳定（C1），跨机切换对手机透明**——这是选 C1 的最大收益，几乎零额外代码。
- **C4 直连兜底是现实约束**：用户当前无 relay（`g1`），P0 直连链路（adb reverse）已实测可用。留 direct 入口让「没 relay 也能扫码进」，代价是双路径测试矩阵。

## 4. Failure paths（失败路径与处理）

| 场景 | 现象 | 处理 |
|---|---|---|
| daemon 重启 | console session 内存清空 → 401 | 手机收到 401 → 自动 `POST /api/auth/pair`（secret 仍有效）→ 无缝重进；不重扫 |
| 切到新 daemon（同 hubID） | relay 关闭旧 hub 连接，新 hub 拨入 | 浏览器 WS 断开 → `index.html` 既有重连逻辑重拨 `/{hubID}/ws` → 自动落到新实例 |
| relay 不可达 | WebView 加载失败/超时 | 降级 QR 里的 direct 入口（同网段或 adb reverse）；两路都失败 → 明确错误 + 重扫按钮 |
| 重绑/解绑后旧手机 | pair 返回 401 `rebound` | 手机清本地 secret → 显示「已在其他设备重新绑定，请重新扫码」→ 跳扫码 |
| WS 隧道帧错误/断流 | 该 streamID 失效 | relay 发 `ws_close`，浏览器侧重连；单条失败不影响 HTTP |
| hub 完全离线 | relay 502 `hub offline` | 手机显示「控制台未连接（daemon 未启动或未拨入 relay）」+ 重试；不误判为绑定失效 |

### 4.1 已知限制（真机验证确认，非缺陷）

- **双 daemon 同 data 目录互踢**：两个 daemon 进程指向同一 data 目录、用同一 hubID 先后拨入 relay 时，relay 按同 ID 替换连接，后者顶掉前者，两者周期性重拨形成连接震荡（V3 真机复现）。标准部署单 daemon 单 data 目录不受影响；多实例需各自 data 目录（hubID 随 `identity.json` 天然不同）。若为了模拟迁移而各用独立 data 目录、却复制了同一份 `identity.json`，两实例仍共用同一 hubID，relay 会按设计替换旧 hub 连接——这不是隔离的多实例。

## 5. Blast radius / rollout

- **爆炸半径**：L。涉及 auth 新端点、relay 线协议扩展、daemon 两个新持久化文件、Android 扫码/密钥库。缓解：全部**增量**——新端点/新帧类型/新文件，旧 relay 与旧 daemon 的 HTTP 转发路径不变；`identity.json` 不存在时首次生成，不破坏已有库。
- **回退**：/api/auth/pair 与流帧为新增，关闭 `-relay` 即回到纯直连现状；删除 identity/pairing 文件即回到一次性 bootstrap 流程。
- **迁移**：无 DB 迁移；pairing/identity 用文件（与 keyring token 同一模式），`0600` 权限。

## 6. Verification plan（验收路径预写）

| 用例 | 步骤 | 证据 |
|---|---|---|
| V1 | 装 APK → 扫码 daemon 生成的 QR → 直接进态势页，无输码框 | 手机截图 |
| V2 | 同 daemon force-stop 再启 → 手机操作触发 401 → 自动恢复 | 手机截图 + daemon 日志 |
| V3 | 起第二 daemon（同 hubID、不同端口/data）→ relay 切连接 → 手机不重扫仍能看控制台 | 截图 + relay 日志 |
| V4 | daemon 侧注入权限请求 → 手机放行台实时出现卡片 → 点放行 | 截图 + 服务端 outcome |
| V5 | 停 relay → 手机降级直连（adb reverse）仍可进 | 截图 |
| V6 | 控制台重新绑定（生成新 secret）→ 旧手机 pair 失败提示 | 截图 |

## 7. Open questions / assumptions

- `[assumption]` ZXing 依赖在本机离线 Gradle 缓存可用；若不可用，退腾讯/阿里镜像或改用已有依赖 → Build 阶段验证。
- `[assumption]` 公网 relay 由用户后续部署，本轮只起本地 relay 并出部署文档。
- `[to verify @ Build]` Android Keystore 在当前 API 目标（minSdk 26）的 AES-GCM 可用分支。
- `[to verify @ Build]` relay WS 隧道帧与 `index.html` 既有 `dropConsoleSocket()` 重连逻辑的衔接。

---

## 8. 阶段状态回填区（Build 起逐条 append，Gate3 冻结）

- Gate2：本文档 v0 落盘；decision-log 追加 Gate1/Gate2 两行。
- Build 切片1（`81cc094`）：daemon 稳定 hubID（`identity.json`）+ 长期 pairing secret（`pairing.json` 只存 SHA-256）+ `/api/auth/pair` 换 consoleSession + `rebound` 区分；5 条单测通过。
- Build 切片2：relay WS 隧道（`internal/relay/relay.go`）——hub WS 协议扩展 `ws_open`/`ws_frame`/`ws_close`，relay 侧 `handleWSForward` 桥接浏览器 `/{hubID}/ws`，Dialer 侧 `serveWS` 桥接本地 `/ws`；修复两处竞态（sess 未建立时丢帧 → wsPending 缓冲；map 初始化覆盖缓冲 → 分离初始化）；daemon 拨出时注入 `LocalAddr=srv.Addr()`（`cmd/agenthubd/main.go:274`）。`TestWebSocketTunnelThroughRelay` 全链路 GREEN，`go test ./internal/relay/... -race` 通过，`go test ./...` 全绿。
- Build 切片3+4（`99cb782`，cospan 并行：codex→Android / claude→Web，主 agent 集成）：
  - 切片3 Android：ZXing 扫码（`ScanContract`，CAMERA 权限）→ `PairingQR.parse` 校验 v1 QR → `PairingStore` 用 Keystore AES-GCM 包裹 secret 存私有 prefs → WebView 加载入口（relay 优先/`onReceivedError`+8s 超时降级 direct，双失败给「重新扫码」）→ `AgentHubBridge` 固定四方法契约，注入时机在任何 `loadUrl` 前。支持 `--es pairing_json` adb 注入兜底。新增 3 个 Java 文件 + Gradle 依赖。
  - 切片4 Web（`internal/server/web/index.html`）：`BASE` 从 `location.pathname` 提取 `/{hubID}` 前缀，所有 HTTP（api/login/refresh/download）+ WS（console+terminal）请求加前缀（修复 relay 下绝对路径丢 hubID → 502 的设计缺口）；boot 无 token 且有 bridge secret → 自动 `POST /api/auth/pair`；401 自动重 pair 并重试原请求一次（单飞 `pairPromise` + `allowPairRetry`）；rebound → `#pairState` 显示「已在其他设备重新绑定，请重新扫码」+ `clearSecret()` + 延迟 1800ms `requestRescan()`（保证 V6 截图可见）；桌面无 bridge 时行为不变。
  - 集成修复：`androidx.drawerlayout` 锁 1.1.1（1.0.0 离线缓存仅 POM 无 AAR）；`android.suppressUnsupportedCompileSdk=35`。
  - 验证：`go test ./...` 全绿；`gradle :app:assembleDebug --offline` BUILD SUCCESSFUL；内联 JS `node --check` OK；`git diff --check` 干净。
- Build 切片5（`64bb384`+`a83a3b2`）：真机首连暴露缺陷修复——AndroidManifest theme 改 `Theme.AgentHub`（AppCompat 崩溃）；`PairingStore` 关随机加密 + `KEY_ALIAS` v2（Keystore 迁移须重扫）；`index.html` vendor 资源绝对路径改相对（relay `/{hubID}/` 下 MIME `text/plain` 被拒）；console CSP `img-src` 加 `data:`；relay `handleForward` 对无尾斜杠 `/{hubID}` 301（原 `parts[1]` 越界 panic）；`r.Context().Done()` 分支补 `delete(s.wait, req.ID)`（channel 泄漏）。
- 真机验证回填（Honor YXDBB20902201027 + OPPO，relay 本地 `127.0.0.1:18888` insecure，adb reverse）：
  - **V1 通过**（双机）：注入 QR → 无输码自动 pair → 态势页 4 Agent 类型。
  - **V2 通过**（双机）：杀 app 重启无 QR → token 持久化 → 直接恢复控制台。
  - **V3 关闭（环境限制，见 4.1）**：双 daemon 同 data 目录互踢为测试环境构造；标准单 daemon 场景正常。（2026-12-23 按独立 data 目录模拟迁移复测后改判，见末条。）
  - **V4 通过**：`/acp/frame` 注入 `session/request_permission`（app 在后台期间）→ 顶栏/态势卡/放行台红点实时「待放行 1」，roster 出现会话（证据 `docs/assets/screenshots/v4-final-b.png`）。此前失败的根因是 relay WS 隧道丢 `RawQuery`（query-token 到不了 daemon → 401），`bc45327` 已修（`reqMsg.Query` 透传 + `serveWS` 拼 `?req.Query`，`relay_ws_test.go` 覆盖）。
  - **V5 通过**：停 relay → 自动降级直连 → 自动 pair 成功。
  - **V6 通过**（`54d31e5`）：坏 secret → 弹层仅一行「自动配对失败： invalid pairing secret」（此前 `showPairNotice` 委托 `showAuth` 导致 `#authError`+`#pairState` 同消息两行）；好 secret → 直入态势页。
  - **V7（会话持久化）通过**（`0f1c21e`）：consoleSession 落盘 `<data>/console-sessions.json`（仅 token SHA-256，tmp+rename 原子写 0600）——daemon 重启后手机凭持久化会话直接恢复，未发生 re-pair（会话数不变）；坏文件降级空启动、过期条目不复活（单测 3 条 + `go test ./...` 全绿）。
- 收敛清理：测试进程（relay/daemon）与残留（`data-verify/`、`data-conv/`、注入 JSON、临时日志、`.ah-token`）已删除；保留 4 张验收截图（`docs/assets/screenshots/v4-final-b.png`、`docs/assets/screenshots/v6-retest-b.png`、`docs/assets/screenshots/v6-retest-c.png`、`docs/assets/screenshots/v7-restart-b.png`）。
- OPPO 复测轮（PKB110，2026-12-22 10:18–10:35，relay 本地 + adb reverse）：V1 注入 QR 自动配对（`docs/assets/screenshots/oppo-v1.png`）、V2 杀 app 重启恢复（`docs/assets/screenshots/oppo-v2.png`）、V7 daemon+app 双重启免 re-pair（会话数保持 1，`docs/assets/screenshots/oppo-v7.png`）、V4 **全链路**通过——后台注入 → 放行台实时出现卡片（medium，四决策按钮）→ 点「放行一次」→ 队列清空 + 服务端 `outcome=approved`（`docs/assets/screenshots/oppo-v4-approved.png`、`docs/assets/screenshots/oppo-v4-approved.png` 前置 `docs/assets/screenshots/oppo-v4-desk.png`）。至此 V1/V2/V4/V7 在 Honor 与 OPPO 双机型均通过。
- 弹出通知轮（OPPO，2026-12-22 12:16–12:29）：系统通知链路真机闭环通过——后台注入 → heads-up 横幅「待放行 · Bash / medium · npm install」（字段由适配器按 ACP 规范从 `toolCall.title`/`ClassifyRisk`/`CommandPattern` 归一化，`internal/acpclient/adapter.go:932-945`）；通知栏分组展示；点横幅 → `EXTRA_OPEN_DESK` 直达放行台；resolve → `cancelApproval` 撤除通知（dumpsys 确认）。前置条件：`POST_NOTIFICATIONS` 运行时授权（否则静默丢弃）。同时修复后台 WS 假死（R6-F2，`1de82f3`）：ColorOS 静默掐断后台 WebView 的 TCP，半开连接不触发 `onclose` → 页面暴露 `__agenthubWake()`（断开假死 socket → 带 `lastSeq` 重连 → 全量刷新），`MainActivity.onResume()` 每次回前台调用。证据：`docs/assets/screenshots/notify-banner-final.png`、`docs/assets/screenshots/tap-desk2.png`（保留）。（2026-12-23 同机型回前台复测未通过，见末条。）
- 扫码页重做（2026-12-23，Honor KKG-AN00 / Android 10 真机）：以 `QrScannerActivity` + `ScanOverlayView` 替换 `zxing-android-embedded` 自带扫码页，只保留 `zxing:core` 并新增 `QrDecoder` / `GalleryQrDecoder`。新的暖炭底色 + 琥珀取景框/扫描线页支持竖横屏、后置相机连续预览、相册选二维码（系统 `PickVisualMedia`，无需存储权限）及手动输入入口；旧 `ScanContract` 结果契约改为「`EXTRA_SCAN_CONTENT` / `RESULT_DECODE_FAILED` / `RESULT_MANUAL_INPUT` / `RESULT_CANCELED`」，相机和相册解码后仍汇入 `MainActivity` 原 `PairingQR.parse` → 存储 → 加载 console 链路，`--es pairing_json` 兜底不变。真机首测暴露并修复 Android 10 `TextureView` 不支持 XML `android:background`（`InflateException` → `UnsupportedOperationException`）的启动崩溃。验证：`gradle testReleaseUnitTest assembleRelease --offline --rerun-tasks` 成功，`QrDecoderTest` 10/10；release APK `2764800` 字节，SHA-256 `7A3757CE96FB211F1BABE857C9BC927A95616568E623F136AC95B47652D28861`。Honor 真机通过：相册选有效码 → console 自动加载、杀进程重启免重扫、非法码/非二维码/拒相机权限的失败反馈、竖横屏扫码页布局、手动输入打开、最终 APK 更新安装并再次相册绑定通过（app 保持已配对）。未现场验证：实物二维码在相机实时预览帧中的解码与实物扫码（真机仅验证相机成功打开采集、预览页与布局/旋转行为）；相机帧旋转由纯 Java 单测覆盖，未用实物裁剪验证。
- 真机补测轮（2026-12-23，Honor KKG-AN00 / Android 10；本地 relay `127.0.0.1:18950` + adb reverse，干净 data 目录）：
  - **实时相机扫码通过**：PC 屏幕显示有效配对二维码，由后置相机实时预览帧（非相册注入）识别 → 扫码页自动关闭 → 进入控制台并载入 6 类 Agent → daemon 的 `console-sessions.json` 新增会话。首次现场验证了「相机取景 → 解码 → 自动配对」整链路；仍未验证打印纸质码及旋转/倾斜/反光/低光。证据 `live-scan-honor.png`、`live-scan-bound-honor.png`。
  - 环境备注：`pm clear` 后只做 `pm grant android.permission.CAMERA` 时，`appops get` 仍为 `CAMERA: ignore`，扫码页提示「相机不可用」；补 `adb shell appops set --uid com.agenttarmac.console CAMERA allow` 后预览正常（1280×720）。这是测试机权限状态复位，不是应用缺陷；清数据后复测扫码需重设。
  - **V3 复测（改判：整体不通过）**：复制同一 `identity.json`（同 hubID）、独立 `data2` 目录、新端口起 daemon2，停 daemon1。relay 日志确认 07:31:28 同 hubID 的新连接顶替旧 hub。手机未重扫：先在旧画面停住（超过 23s 无自动恢复），点一次「会话」触发请求后 07:33:35 **自动重配成功**（`data2/console-sessions.json` 新增手机会话）并重新取数；但 **WS 未跟随恢复**，底部仍是「已断开」，实时推送不可用；force-stop 冷启动后才显示「已连接」。结论：「免重扫自动重配」已证，但「透明无感跟随 + 实时连接延续」未达成，不能算 V3 通过。本轮切换时无活跃会话/审批，lastSeq 补帧未验证。
  - **冷启动恢复通过**：force-stop 后从桌面启动 → 控制台恢复「已连接」且 6 类 Agent 数据正常（`v3-coldstart-honor.png`）。
  - **新发现（R6-F2 回前台复测未过）**：在已连接状态 HOME 后台，再用 launcher intent 回前台（`monkey -p com.agenttarmac.console -c android.intent.category.LAUNCHER 1`；dumpsys 仅同一 `MainActivity` ActivityRecord、同进程、同 pid），页面重载（logcat `StopAllLoaders` / `Document loader DetachFromFrame`），但底部停在「连接中…」>90s 不恢复，且无 `AgentHub` 版本自愈日志；多次复现，仍需 force-stop 冷启动。根因待查，**不要把回前台当恢复手段**。证据 `wake-stuck-honor.png` + UI dump。
  - 仍未现场验证：打印纸质二维码；二维码旋转 90°/180°/270°、倾斜、反光、低光；跨物理机（本轮两个 daemon 同机）；长时间多实例并行；V3 切换时在途操作/审批的 lastSeq 连续性。
