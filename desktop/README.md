<p align="center">
  <img src="../docs/assets/logo.svg" alt="AgentTarmac 桌面客户端图标" width="96">
</p>

<h1 align="center">AgentTarmac 桌面客户端</h1>

<p align="center">
  <strong>一个双击就能用的本机 AI Agent 值班室。</strong><br>
  Electron 壳负责拉起 daemon、接好连接器、打开控制台；你只管派任务和按放行。
</p>

<p align="center">
  <img src="https://img.shields.io/badge/electron-desktop-1E90FF?logo=electron" alt="Electron 桌面客户端">
  <img src="https://img.shields.io/badge/setup-one%20command-FFB000" alt="一条命令启动">
  <img src="https://img.shields.io/badge/auth-bootstrap%20code-7C3AED" alt="一次性登录码鉴权">
  <img src="https://img.shields.io/badge/platform-Windows-1E90FF" alt="Windows 平台">
</p>

<p align="center">
  <img src="../docs/assets/console-board.png" alt="AgentTarmac 桌面客户端打开后的任务看板界面" width="820">
</p>

## 它替你做了什么？

- 🚀 **自动拉起 daemon**：优先连接已有的 `http://127.0.0.1:8799`；连不上就按配置找可执行文件并启动；
- 🔑 **登录不用手粘 Token**：本壳自己拉起 daemon 时捕获一次性 bootstrap code，自动兑换 8h 浏览器会话；读到已有 daemon Token 时走 `/api/auth/refresh`；
- 🔌 **接好常用 Agent 连接器**：仅在本壳自己拉起 daemon 时启动 opencode / hermes connector，避免与 `launcher\start.ps1` 重复拉进程；
- 🗂️ **原生目录选择**：派发任务时用系统目录选择框，不用在浏览器里一层层点；
- 🪟 **单实例窗口**：重复启动只聚焦已打开窗口；外链走系统浏览器；关闭窗口回收本壳拉起的 daemon / connector 子进程。

> 会话只写 `sessionStorage["agenthub.token"]`；长期 daemon Token 不进入页面。

## 开发运行

```powershell
# 1) 构建 daemon 与 connector（壳会自动拉起它们）
cd D:\DevTools\AgentHub
go build -o bin\agenthubd.exe .\cmd\agenthubd
go build -o bin\agenthub-connect.exe .\cmd\agenthub-connect

# 2) 安装依赖（首次会下载 Electron 运行时）
cd desktop
npm install

# 3) 启动
npm start
```

## 行为说明

- 优先连接 `AGENTHUB_DAEMON_URL`（默认 `http://127.0.0.1:8799`）上已运行的 daemon；
- 不可达时按顺序查找 `AGENTHUBD_PATH` → 仓库 `bin\agenthubd.exe` → 安装包内 `resources\bin\agenthubd.exe`，找到即拉起；
- **数据目录策略**：`AGENTHUB_DATA` 环境变量 → 用户数据目录下 `AgentHub/data`。daemon Token 默认存放在 OS 凭据库，不再依赖明文文件；仅兼容仍在使用 `data/token` 的旧客户端时才需要 `-legacy-token-file`；
- 仅当**本壳自己拉起** daemon 时才拉起 opencode / hermes connector（daemon 已在运行说明 `launcher\start.ps1` 已起好，避免重复进程）：
  - opencode：`AGENTHUB_OPENCODE_PATH` 或 `D:\DevTools\npm-global\node_modules\opencode-ai\bin\opencode.exe`，参数 `acp`；
  - hermes：`AGENTHUB_HERMES_PATH` 或 `%LOCALAPPDATA%\hermes\bin\hermes-acp.exe`，**无位置参数**（它本身就是 ACP stdio server），需设 `MSYS_NO_PATHCONV=1`；
- 外链走系统浏览器；关闭窗口即退出并回收本壳拉起的 daemon / connector 子进程；
- 单实例：重复启动只会聚焦已打开窗口（`app.requestSingleInstanceLock()`）。

## 打包安装程序

```powershell
# 目录级打包（不生成安装器，最快验证产物）
npm run pack

# NSIS 安装包 + 便携版（输出到 desktop\dist\）
npm run dist
```

产物：

| 文件 | 用途 |
|---|---|
| `desktop\dist\AgentTarmac-Setup-0.2.0.exe` | NSIS 安装包（创建桌面 + 开始菜单快捷方式，卸载器 `Uninstall AgentTarmac.exe`） |
| `desktop\dist\AgentTarmac-Portable-0.2.0.exe` | 免安装便携版，双击即用 |
| `desktop\dist\win-unpacked\AgentTarmac.exe` | 解包目录，等价于安装后内容 |

打包配置要点（`package.json` 的 `build` 字段）：

- `extraResources` 内嵌 `bin\agenthubd.exe` / `bin\agenthub-connect.exe` 与 `icon.ico`，因此安装后无需预装 daemon；
- `win.icon` = `icon.ico`（16–256 多尺寸 ICO，深色圆角板 + AgentTarmac「汇流过闸」标志）；
- `nsis.oneClick: false` + `allowToChangeInstallationDirectory: true`，用户可选安装目录；
- 未配置代码签名证书 → 安装包不签名（electron-builder 会提示 `signing is skipped`），安装时可能有 SmartScreen 提示。

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `AGENTHUB_DAEMON_URL` | `http://127.0.0.1:8799` | 控制台地址 |
| `AGENTHUB_DATA` | 见上 | daemon 数据目录；仅影响兼容旧 `token` 文件的读取路径，不影响 OS 凭据库 |
| `AGENTHUBD_PATH` | 自动查找 | daemon 可执行文件路径 |
| `AGENTHUB_KEYRING_SERVICE` | `AgentHub` | daemon Token 所在的 OS 凭据库服务名 |
| `AGETHUB_CONNECT_PATH` | 自动查找 | connector 可执行文件路径 |
| `AGENTHUB_OPENCODE_PATH` / `AGENTHUB_HERMES_PATH` | 本机默认 | connector 目标 CLI |

> 托管派发的 Agent 现在统一走 ACP 适配器（不再注入 hub-hook）：`claude-agent-acp` / `codex-acp` 需在 PATH 上（`npm i -g @agentclientprotocol/claude-agent-acp` 或 `codex-acp`），缺失时任务派发直接失败并给出可操作错误。

## 已知边界

- **opencode / hermes 会话依赖本机已安装的 CLI**：安装包不含这两个第三方 CLI，缺失时壳会跳过对应 connector 并在日志中说明；
- **旧版 hook 的 token 对齐**：daemon 现在默认把 Token 存入 OS 凭据库并移除明文 `data/token`。仍从 `data/token` 读取硬编码 Token 的 Claude Code / Codex hook 需要改用 `$AGENTHUB_TOKEN` / `-token`，或启动 daemon 时显式加 `-legacy-token-file`；桌面壳的控制台登录不依赖明文文件；
- 从某些终端（如 DeepSeek Harness 会话）启动时，环境可能带 `ELECTRON_RUN_AS_NODE=1`，会使 Electron 二进制退化为纯 Node 并静默退出（exit 0）。桌面双击由 explorer.exe 启动不受影响；防御性入口见 `launcher\launch-native.vbs`；
- 自动更新（决策 F）依赖发布渠道与签名，规划于 M3（见 [docs/roadmap.md](../docs/roadmap.md)）；本地 v1 通过重打包更新。

## 许可

与仓库一致，MIT 许可，见 [LICENSE](../LICENSE)。
