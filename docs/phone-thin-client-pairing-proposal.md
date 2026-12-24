# 手机瘦客户端「一次扫码绑定 · 无感跟随 daemon」方案（待审核）

> 状态：**方案稿（已并入问题卡片审核决策），未修改任何产品代码**。分阶段理解经用户确认后进入实施。
> 依据：对 `android/app/src/main/java/com/agenttarmac/console/MainActivity.java`、`internal/server/console_auth.go`、`internal/server/server.go`、`internal/relay/relay.go`、`cmd/agenthubd/main.go`、`internal/server/web/index.html` 的只读检查。
> 凡无法从代码确认的判断，均标注「待确认」，不做假设。

---

## 0. 一句话结论

把「一次性引导码 + 8h 会话 + 手机硬编码地址」升级为「**扫码一次写入长期配对凭据 + 会话自动续期 + 稳定入口路由**」：手机 APK 退化成只负责扫码 / 凭据保管 / 401 自动续期 / 加载 WebView 的瘦壳，daemon 重启、实例切换、端口变化都不再让用户重新输码。

---

## 1. 现状与痛点（全部基于代码事实）

| 环节 | 现状（代码依据） | 导致的体验问题 |
|---|---|---|
| 手机地址 | `MainActivity.java:30` `CONSOLE_URL = "http://127.0.0.1:8799/"` 硬编码，靠 `adb reverse` 把手机回环口转到 PC | 换机器、换端口、非 adb 场景直接连不上；用户要懂 adb |
| 首次认证 | 启动打印一次性 bootstrap code（`server.go:84`、`console_auth.go:55`），手机 `SharedPreferences` 存码（`MainActivity.java:31-32`），页面登录后 JS 自动填码提交 | 用户要去 daemon 终端抄 6 字节码，手动输入 |
| 会话有效期 | `ConsoleSessionTTL = 8h`、绝对 24h（`console_auth.go:19,21`），token 存在 WebView `localStorage`（`MainActivity.java:47`） | 8h 后或 daemon 重启即失效 |
| daemon 切换 | `consoleSessions` 是**内存 map**（`console_auth.go:58`），daemon 重启即清空；bootstrap code 用后即焚（`console_auth.go:151-152`） | **每次 daemon 重启 → 手机全部 session 失效 → 必须重新抄新码**（用户当前痛点） |
| 401 处理 | WebView 侧 `api()` 遇 401 清 token 弹登录层（`index.html:1251-1255`），手机侧 `authRejected()` 清码弹原生输入框（`MainActivity.java:139-145`） | 无后台自动恢复路径，用户被迫介入 |
| 发现能力 | relay 已有 `hubID → 在线连接` 路由（`relay.go:39,108-113`）和出站 Dialer 自动重连（`relay.go:228`），但默认关闭、需手动 `-relay` / `-relay-hub-id`；手机端**无任何发现/扫码能力**（`build.gradle.kts` 无相机/扫码依赖） | 现成路由能力没被手机用上 |

**一句话现状**：认证信任链是「人肉抄一次性码 → 短时 session」，且地址与码都绑定在某一次 daemon 进程上，所以进程一换链路就断、用户就得重输。

---

## 2. 目标 / 非目标

**目标**
1. 用户**只扫码一次**，之后不再输入任何引导码 / token。
2. daemon 重启、换实例、换端口时，手机**无感**看到同一个控制台。
3. APK 真正变瘦：业务、UI、交互全在 WebView，原生层只做「扫码 + 凭据保管 + 401 自动续期 + 壳」。

**非目标（本轮不做）**
- 不重做控制台功能、不改业务逻辑、不改 PRD 已有功能边界。
- 不做账号体系 / 多用户 / 云端控制台托管。
- 不引入必须依赖公网的服务（relay 仍是用户自托管、默认关）。
- 不削弱现有安全边界（token 不出 WebView、daemon Bearer 在 keyring、relay 不落地）。

---

## 3. 审核决策（已确认）

问题卡片的 6 项回答已收到，整合如下：

| 决策项 | 你的选择 | 对方案的影响 |
|---|---|---|
| daemon 切换范围 | 两者都要 | 终态覆盖同机重启 + 跨机/跨实例切换 |
| relay 部署 | 没有，先做轻量版 | **P0 不依赖 relay**；relay 放到 P1 |
| relay 实时事件流 | A1 补 WS 透传 | P1 做 relay 时补 WS 隧道，不做轮询兜底 |
| 扫码库 | ZXing | 引入 ZXing，不加 Google Play 服务依赖 |
| 二维码内容 | 包含入口地址 | 扫码即绑定入口；换入口重扫一次 |
| 多设备绑定 | 不需要 | 一次一台，重新绑定即替换旧 secret |

### 决策张力与处理

q1「两者都要」与 q2「没有 relay，先做轻量版」存在张力：前者是**终态目标**，后者是**当前实施约束**。按**分阶段**整合，不视为矛盾：

- **P0（轻量版，无 relay）**：稳定 hubID + pairing secret + ZXing 扫码（二维码含 `host:port` 入口）+ 401 自动续期 + Keystore。解决同机 daemon 重启免输码；换端口/换机器时**重扫一次码**即可恢复（入口写在码里，无需输引导码）。
- **P1（relay 版）**：部署 relay + 补 WS 透传（A1）+ 二维码入口改为 relay URL。此时跨机器/实例切换**真正无感**，实时事件流完整。

> 若这个分阶段理解与你的意图不符，请指出；否则按此进入实施。

---

## 4. 方案设计

### 4.1 总体机制：三件事解耦

把现在绑死在「一次进程」上的三样东西拆开，各自稳定：

| 维度 | 现状（绑定进程） | 目标（稳定） |
|---|---|---|
| **身份** | bootstrap code 每次启动随机、用后焚 | **稳定 hubID**：持久化到 `<data>/identity.json`，跨重启不变 |
| **凭据** | 8h session，重启即失效 | **长期配对凭据 pairing secret**：扫码一次写入，daemon 侧持久化 hash，手机侧存 Keystore；用它按需换短时 session |
| **入口** | 硬编码 `127.0.0.1:8799` | **稳定入口**：二维码里写死「relay URL + hubID」或「host:port」，daemon 换实例只要入口不变即无感 |

三者组合后，daemon 切换只影响「当前在线连接」，不影响身份和凭据 —— 手机自然无感。

### 4.2 方案 A（推荐）：稳定 hubID + pairing secret + relay 路由

**二维码内容（一次扫码即绑定全部三要素）**
```
agenttarmac://pair?v=1&e=<入口>&h=<hubID>&s=<pairing-secret>
```
- `e` 入口：relay 的 `https://relay.example/<hubID>/` 或直连 `http://<host>:<port>/`
- `h` 稳定 hubID（对应 `relay -relay-hub-id`）
- `s` 一次性下发的**配对密钥**（32 字节随机；daemon 侧只存 hash，和现有 `hashToken` 同思路）

**绑定流程（用户只做一次）**
1. 控制台「设置」页新增「绑定手机」按钮 → 生成一个**短期有效**（如 5 分钟）、**一次性**的二维码（上面格式），同时在 daemon 侧落 `pairing_secret_hash`。
2. 手机扫码 → 原生层解析 → 把 `入口 / hubID / secret` 存进 **Android Keystore**（不落 SharedPreferences 明文）。
3. 手机 WebView 加载入口 → 401 → 自动用 secret 调新接口 `POST /api/auth/pair` 换 8h session token → 注入 WebView → 进入控制台。

**日常启动流程（零输入）**
- 手机打开 APK → 从 Keystore 读入口/hubID/secret → 加载 WebView → 401 时自动 `pair` 续期 → 直达态势页。
- 8h 到期同理自动续期，用户全程无感。

**daemon 切换流程（无感的关键）**
- 新 daemon 用**同一个 hubID** 重连 relay → relay 把该 hubID 的流量路由到新连接（`relay.go:108-113` 已实现“旧连接替换”）。
- 手机的 secret 因 daemon 侧持久化 hash 依然有效 → 下次请求 401 自动换 token → 无感。
- 换机器/换端口：只要二维码里写的是 relay 入口，手机地址不变；写的是直连地址则入口变了需重扫（**这是直连形态的固有限制，见 4.5**）。

**必须补的一块：relay 的 WebSocket 透传（P1，已决策 A1）**
- 控制台实时事件流走 WebSocket（`index.html` 的 `dropConsoleSocket()` / 重连逻辑），而现有 relay `handleForward` 只转发普通 HTTP，header 白名单只有 `Authorization`/`Content-Type`（`relay.go:168-173`），**不转发 `Upgrade`/`Connection`**。
- 后果：经 relay 访问时，页面能加载、API 能调，但**实时事件流拿不到**（态势页不刷新、审批请求不推送）。
- **已选 A1**：给 relay 增加 WS 隧道（在 hub 侧把 `/ws` 升级请求也走 WS-over-WS 管道），改动中等但体验完整；不做轮询兜底。此项归入 P1，与 relay 部署同步实施。

### 4.3 方案 B（备选/补充）：局域网 mDNS 发现 + 直连

- daemon 在局域网广播 `_agenttarmac._tcp`（携带 hubID + 当前 `host:port`），手机用 Android `NsdManager` 发现后直连。
- 优点：不依赖公网 relay，同 Wi-Fi 下换端口自动重发现。
- 缺点：跨网段失效、Android 各厂商 mDNS 兼容性参差、仍需 pairing secret 续期（否则重启后 session 问题依旧）。
- 定位：**A 的补充**，用于"无 relay 的同网场景"，不建议单独作为主方案。

### 4.4 方案 C（不推荐）：官方配对/账号服务

- 引入中心化服务：daemon 与手机用同一账号登录，服务做路由与凭据托管。
- 优点：最产品化、跨网最稳。
- 缺点：引入服务端依赖和运维成本，与"默认关、自托管"现状冲突，工作量大。
- 定位：仅当未来要做 SaaS 时再评估。

### 4.5 三方案对比

| 维度 | A 推荐（relay + pairing） | B 补充（mDNS 直连） | C 不推荐（账号服务） |
|---|---|---|---|
| 扫码一次后免输码 | ✅ | ✅（仍需 secret 续期） | ✅ |
| daemon 重启无感 | ✅ | ✅ | ✅ |
| 换机器/换端口无感 | ✅（relay 路由） | ⚠️ 仅同网段 | ✅ |
| 跨网可用 | ✅（有公网 relay 时） | ❌ | ✅ |
| 实时事件流 | ⚠️ 需补 relay WS | ✅（直连） | ✅ |
| 新增依赖 | relay WS 改动 | 无（用系统 NsdManager） | 服务端 |
| 与现状冲突 | 小（复用 D8） | 小 | 大 |

---

## 5. 改动清单（按模块，实施阶段执行）

**daemon 侧**
- 持久化稳定 hubID：`<data>/identity.json`（复用现有 `-relay-hub-id`，缺省时生成并落盘）。
- 新增 `POST /api/auth/pair`：`{secret}` → 换短时 session token（等价于现有 `handleConsoleLogin` 的签发逻辑，但凭据是持久化 secret 而非一次性 code）；失败计数/限流复用现有 `authThrottle`。
- 新增二维码生成接口（控制台设置页调用）：返回一次性、短期有效的 pairing 串；daemon 侧只存 hash。
- pairing secret 的持久化与轮换（可撤销、可重新绑定）。

**relay 侧**
- 按 4.2 决策补 WS 透传（A1）或确认接受轮询兜底（A2）。

**Android 侧**
- 引入扫码（推荐 `ZXing` 或 ML Kit Barcode，**待确认**是否允许新增依赖）。
- Keystore 存入口/hubID/secret；`MainActivity` 改造成：有绑定→自动续期+加载；无绑定→引导扫码。
- 401 自动续期：把现在 `authRejected()` 弹输入框改为「自动 pair 续期」，仅续期彻底失败才降级提示。
- 去掉 `CONSOLE_URL` 硬编码，改从 Keystore 读取口。

**Web 控制台侧**
- 设置页新增「绑定手机 / 重新绑定 / 解绑」入口与状态展示。
- 401 时若 JS 侧能拿到 WebView 注入的续期能力，优先走续期；否则由原生层接管（与 Android 侧协同，避免双层弹登录层）。

---

## 6. 安全设计

- 配对 secret 32 字节随机，daemon 侧**只存 hash**（沿用 `hashToken`），泄露 hash 无法反推。
- 二维码**一次性 + 短期有效**（建议 5 分钟），被扫后即失效，防肩窥/截图复用。
- 手机侧 secret 存 **Android Keystore**，不落明文 SharedPreferences。
- 保留现有边界：session token 不出 WebView、daemon Bearer 继续在 keyring、relay 不落地、Authorization 白名单不放宽给其他 header。
- 解绑：清 daemon 侧 secret hash + 手机 Keystore 条目；旧 secret 立即失效。

---

## 7. 验收标准（可执行、可验证）

1. **一次绑定免输码**：新装 APK → 扫一次码 → 进入控制台；杀死 APK 重开、8h 后重开，均直达态势页，无任何输入框。
2. **daemon 重启无感**：绑定后重启 daemon → 手机下次操作自动续期成功，控制台数据正常显示，无「会话已失效」提示。
3. **实例切换无感（A 方案）**：同一 hubID 在另一端口/机器启动并连 relay → 手机入口不变、自动路由到新实例、数据一致。
4. **实时性**：审批请求 / 事件流在手机上能实时到达（若选 A2 轮询，需明确轮询间隔与延迟上限并接受）。
5. **二维码安全**：二维码 5 分钟后失效；同一码被扫两次第二次失败；daemon 侧无 secret 明文。
6. **解绑生效**：控制台点解绑后，手机旧 secret 续期返回 401，手机回到扫码引导页。
7. **无降级弹窗**：正常使用路径上，`authRejected` 原生输入框不再出现（只保留"续期彻底失败"的兜底）。

---

## 8. 审核决策记录（问题卡片已回答）

| # | 问题 | 你的选择 |
|---|---|---|
| 1 | daemon 切换范围 | 两者都要（同机重启 + 跨机/跨实例切换） |
| 2 | relay 部署 | 没有，先做轻量版（P0 不依赖 relay） |
| 3 | relay 实时事件流 | A1 补 relay WS 透传（不做轮询兜底） |
| 4 | 扫码库 | ZXing |
| 5 | 二维码内容 | 包含入口地址（relay URL / host:port） |
| 6 | 多设备绑定 | 不需要（一次一台，重绑替换） |

上述决策的整合方式见第 3 节「决策张力与处理」。

---

## 9. 迭代建议（按已确认决策重排）

- **P0（轻量版，先解痛点，不依赖 relay）**
  - daemon：稳定 hubID 持久化；`POST /api/auth/pair`；pairing secret 持久化 hash（单设备）；二维码生成接口（含 `host:port` 入口）。
  - Android：ZXing 扫码；Keystore 存入口/hubID/secret；401 自动续期；去掉 `CONSOLE_URL` 硬编码。
  - Web：设置页「绑定手机 / 重新绑定 / 解绑」入口。
  - 验收：一次扫码免输码、daemon 重启无感、换端口/换机器重扫一次码即可恢复。
- **P1（relay 版，真正无感跨实例）**
  - 部署 `cmd/agenthub-relay`；**A1 补 relay WS 透传**；二维码入口改为 relay URL + hubID；hubID 与 relay 注册打通。
  - 验收：跨机器/实例切换零重扫、实时事件流完整。
- **P2（体验增强，按需）**
  - mDNS 局域网直连（B）作为无 relay 同网补充；二维码有效期/视觉优化；解绑体验细化。
  - **不做**：多设备绑定与单独撤销（已确认不需要）。

---

## 附：本方案与现有功能边界的关系

- **不新增业务功能**：所有"优化"都作用在认证凭据、地址发现、原生壳三个已有环节，没有给控制台加新业务。
- **新增项已标注**：`pairing secret`、`/api/auth/pair`、二维码绑定入口、relay WS 透传属于**新增**（为解决痛点而引入），已在第 5 节逐条列出，不与既有优化混淆。
