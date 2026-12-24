// AgentTarmac 原生桌面壳（决策 D）：Electron 主进程。
// 职责：
//   1. 本机模式：确保 daemon 在 127.0.0.1:8799 运行（不在则用与 launcher/start.ps1
//      完全一致的参数拉起），捕获一次性引导码或 daemon token 换取短时 console 会话；
//   2. 远程模式：粘贴与手机相同的 Hub 配对二维码 JSON，经 relay 入口（优先）或
//      直连入口打开同一个 Hub 的控制台；preload 把 pairing secret 同步交给页面，
//      页面走 /api/auth/pair 自动配对，之后与手机端共享同一份服务端状态与 WS 事件；
//   3. 若由本壳拉起 daemon，则一并拉起 opencode/hermes 常驻 connector（四端会话可用）；
//   4. 远程配对凭据用 Electron safeStorage（Windows DPAPI）加密后落盘，不写日志。
"use strict";

const { app, BrowserWindow, shell, dialog, ipcMain, Menu, safeStorage } = require("electron");
const { spawn } = require("child_process");
const crypto = require("crypto");
const fs = require("fs");
const http = require("http");
const path = require("path");
const { parsePairingPayload, candidateEntries } = require("./connection");

// 测试/多实例隔离：允许把 Electron userData 与配对配置一起指向临时目录。
if (process.env.AGENTHUB_USER_DATA) {
  const isolated = path.resolve(process.env.AGENTHUB_USER_DATA);
  fs.mkdirSync(isolated, { recursive: true });
  app.setPath("userData", isolated);
}

const DAEMON_URL = (process.env.AGENTHUB_DAEMON_URL || "http://127.0.0.1:8799").replace(/\/+$/, "");
const ADDR = DAEMON_URL.replace(/^https?:\/\//, "");
const SESSION_KEY = "agenthub.token"; // 与 internal/server/web/index.html 的 storeSession 一致
const TITLE = "AgentTarmac";
const OPEN_CONNECT_ON_START = process.argv.includes("--connect");

// 本机规范数据目录：与 launcher/start.ps1、CC/Codex hook 共用同一份 token。
// 壳若另起 daemon 时复用此目录，token 与 hook 硬编码值一致，避免 401 → fail-closed 全 deny。
// AGENTHUB_DATA 环境变量优先；否则使用 Electron userData 下的 AgentHub/data。
const DEFAULT_DATA_DIR = path.join(app.getPath("userData"), "AgentHub", "data");

function resolveDataDir() {
  if (process.env.AGENTHUB_DATA) return process.env.AGENTHUB_DATA;
  try {
    if (fs.existsSync(path.join(DEFAULT_DATA_DIR, "token"))) return DEFAULT_DATA_DIR;
  } catch (_) {}
  return path.join(app.getPath("userData"), "data");
}

function tokenFileOf(dataDir) {
  return path.join(dataDir, "token");
}

function readToken(dataDir) {
  const candidates = [
    process.env.AGENTHUB_DATA && tokenFileOf(process.env.AGENTHUB_DATA),
    tokenFileOf(dataDir),
    tokenFileOf(DEFAULT_DATA_DIR),
  ].filter(Boolean);
  for (const p of candidates) {
    try {
      const raw = fs.readFileSync(p, "utf8").trim();
      if (raw.length >= 32) return raw;
    } catch (_) {}
  }
  return null;
}

// 可执行文件查找：环境变量 → 仓库构建产物 → 桌面包内 resources。
function findBinary(envKey, names) {
  const candidates = [];
  if (process.env[envKey]) candidates.push(process.env[envKey]);
  for (const n of names) {
    candidates.push(path.join(__dirname, "..", "bin", n)); // 开发态：desktop/../bin
    candidates.push(path.join(__dirname, "bin", n));
    candidates.push(path.join(process.resourcesPath || "", "bin", n)); // 打包态：resources/bin
    candidates.push(path.join(process.resourcesPath || "", n));
    candidates.push(path.join(__dirname, "..", n)); // 兼容旧布局
  }
  for (const p of candidates) {
    try {
      if (p && fs.existsSync(p)) return p;
    } catch (_) {}
  }
  return null;
}

function findIcon() {
  const candidates = [
    path.join(__dirname, "icon.ico"),
    path.join(process.resourcesPath || "", "icon.ico"),
    path.join(__dirname, "..", "launcher", "AgentTarmac.ico"),
  ];
  for (const p of candidates) {
    try {
      if (fs.existsSync(p)) return p;
    } catch (_) {}
  }
  return undefined;
}

function fetchHealth(timeoutMs) {
  return new Promise((resolve) => {
    const req = http.get(DAEMON_URL + "/healthz", { timeout: timeoutMs }, (res) => {
      res.resume();
      resolve(res.statusCode === 200);
    });
    req.on("timeout", () => {
      req.destroy();
      resolve(false);
    });
    req.on("error", () => resolve(false));
  });
}

let daemonProc = null;
const connectorProcs = [];
let mainWindow = null;
let connectWindow = null;
let connectNotice = null;
let activeRemote = null;
let runtimeMode = "local";

// 远程配对配置：与 Electron 的 userData 放在一起；测试可用环境变量隔离。
function connectionFilePath() {
  return process.env.AGENTHUB_DESKTOP_CONNECTION || path.join(app.getPath("userData"), "connection.json");
}

function loadRemoteProfile() {
  const file = connectionFilePath();
  let text;
  try {
    text = fs.readFileSync(file, "utf8");
  } catch (e) {
    if (e && e.code === "ENOENT") return { profile: null };
    return { profile: null, error: "读取已保存的远程配对失败：" + ((e && e.message) || e) };
  }
  try {
    const rec = JSON.parse(text);
    if (!rec || rec.version !== 1 || typeof rec.secret !== "string" || !rec.secret) {
      throw new Error("配对配置格式不正确");
    }
    if (!safeStorage.isEncryptionAvailable()) {
      throw new Error("系统安全存储不可用，无法解密已保存的配对凭据");
    }
    const secret = safeStorage.decryptString(Buffer.from(rec.secret, "base64"));
    const profile = parsePairingPayload(
      JSON.stringify({ v: rec.v, hubID: rec.hubID, secret, entry: rec.entry })
    );
    return { profile };
  } catch (e) {
    return { profile: null, error: "已保存的远程配对无法使用：" + ((e && e.message) || e) };
  }
}

function saveRemoteProfile(profile) {
  if (!safeStorage.isEncryptionAvailable()) {
    throw new Error("系统安全存储暂不可用，无法安全保存配对凭据；请稍后重试");
  }
  const rec = {
    version: 1,
    v: profile.v,
    hubID: profile.hubID,
    entry: profile.entry,
    secret: safeStorage.encryptString(profile.secret).toString("base64"),
    savedAt: new Date().toISOString(),
  };
  const file = connectionFilePath();
  fs.mkdirSync(path.dirname(file), { recursive: true });
  const tmp = file + "." + process.pid + ".tmp";
  fs.writeFileSync(tmp, JSON.stringify(rec, null, 2), { encoding: "utf8", mode: 0o600 });
  fs.renameSync(tmp, file);
}

function removeRemoteProfile() {
  try {
    fs.unlinkSync(connectionFilePath());
  } catch (e) {
    if (!e || e.code !== "ENOENT") throw e;
  }
}

function describeNetworkError(e) {
  if (!e) return "网络错误";
  if (e.name === "TimeoutError" || e.name === "AbortError") return "连接超时";
  const code = e.cause && e.cause.code;
  if (code) return code;
  return e.message || "网络错误";
}

async function fetchWithTimeout(url, options, timeoutMs) {
  return fetch(url, Object.assign({}, options || {}, { signal: AbortSignal.timeout(timeoutMs || 5000) }));
}

// 向 /api/auth/pair 真实交换一次，既验证 secret 有效，也确认入口可达。
// 返回的 console session 只是一次性探针，不写回页面；页面会自己配对并持有会话。
async function verifyRemoteProfile(profile) {
  const failures = [];
  for (const candidate of candidateEntries(profile)) {
    let res;
    try {
      res = await fetchWithTimeout(
        new URL("api/auth/pair", candidate.url).toString(),
        {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify({ secret: profile.secret }),
        },
        6000
      );
    } catch (e) {
      failures.push(candidate.label + "不可达（" + describeNetworkError(e) + "）");
      continue;
    }
    let body = {};
    try {
      body = (await res.json()) || {};
    } catch (_) {}
    if (res.ok && body.token) return { ok: true, via: candidate.kind };
    if (res.status === 401) {
      if (body.code === "rebound") {
        return {
          ok: false,
          error: "这组配对已失效：Hub 已在其他设备上重新绑定。请在 Hub 重新生成二维码后再粘贴。",
        };
      }
      return {
        ok: false,
        error: "配对密钥无效。请确认粘贴的是最新的完整二维码内容（JSON），且没有被截断。",
      };
    }
    failures.push(candidate.label + "返回 HTTP " + res.status);
  }
  return { ok: false, error: "无法连接这个 Hub：" + failures.join("；") };
}

// 只用来确认入口拿到的是 AgentTarmac 控制台（relay 无在线 hub 时返回 502）。
async function probeConsoleEntry(url) {
  const res = await fetchWithTimeout(url, { method: "GET" }, 5000);
  const text = await res.text();
  if (!res.ok) throw new Error("HTTP " + res.status);
  if (!text.includes("AgentTarmac") || !text.includes("slConn")) {
    throw new Error("入口返回的不是 AgentTarmac 控制台");
  }
}

// postJSON is the smallest HTTP helper the shell needs: it exchanges the
// one-time bootstrap code (or a daemon token) for a console session.
function postJSON(url, body, headers) {
  return new Promise((resolve, reject) => {
    const data = Buffer.from(JSON.stringify(body || {}));
    const req = http.request(
      url,
      {
        method: "POST",
        headers: Object.assign(
          { "Content-Type": "application/json", "Content-Length": data.length },
          headers || {}
        ),
        timeout: 5000,
      },
      (res) => {
        let buf = "";
        res.on("data", (c) => (buf += c));
        res.on("end", () => {
          if (res.statusCode !== 200) {
            reject(new Error("HTTP " + res.statusCode + ": " + buf.slice(0, 200)));
            return;
          }
          try {
            resolve(JSON.parse(buf));
          } catch (e) {
            reject(e);
          }
        });
      }
    );
    req.on("timeout", () => req.destroy(new Error("timeout")));
    req.on("error", reject);
    req.write(data);
    req.end();
  });
}

// mintConsoleSession returns a short-lived console session token (or null).
// Primary path: the bootstrap code captured from the daemon's stdout when this
// shell started it. Fallback: a readable daemon token (legacy file or
// AGENTHUB_TOKEN), exchanged through /api/auth/refresh — the same CLI-assisted
// login channel the server exposes. No long-lived token ever reaches the page.
async function mintConsoleSession(logger, opts) {
  const options = opts || {};
  if (options.bootstrapCode) {
    try {
      const res = await postJSON(DAEMON_URL + "/api/auth/session", { code: options.bootstrapCode });
      if (res && res.token) {
        logger("console session minted via bootstrap code");
        return res.token;
      }
    } catch (e) {
      logger("bootstrap login failed: " + e.message);
    }
  }
  if (options.daemonToken) {
    try {
      const res = await postJSON(
        DAEMON_URL + "/api/auth/refresh",
        {},
        { Authorization: "Bearer " + options.daemonToken }
      );
      if (res && res.token) {
        logger("console session minted via daemon token");
        return res.token;
      }
    } catch (e) {
      logger("daemon-token login failed: " + e.message);
    }
  }
  return null;
}

async function ensureDaemon(logger) {
  if (await fetchHealth(1500)) {
    logger("daemon already running at " + DAEMON_URL + "（复用，不重复拉起）");
    // An external daemon keeps its token in the OS keyring; a legacy token
    // file may still be readable. Either way, no bootstrap code is available
    // here — the console falls back to its login form.
    return { started: false, token: readToken(resolveDataDir()), bootstrapCode: null };
  }

  const bin = findBinary("AGENTHUBD_PATH", ["agenthubd.exe", "agenthubd"]);
  if (!bin) {
    throw new Error(
      "未找到 agenthubd 可执行文件，也未检测到运行中的 daemon。\n" +
        "请先在仓库根目录执行 go build -o bin/agenthubd.exe ./cmd/agenthubd，\n" +
        "或用 AGENTHUBD_PATH 指定路径。"
    );
  }

  const dataDir = resolveDataDir();
  // The shell owns this daemon, so it chooses the daemon token: connectors and
  // the console auto-login both need it. Passing -token also keeps the token
  // out of the OS keyring for this transient instance.
  const daemonToken = crypto.randomBytes(32).toString("hex");
  let bootstrapCode = null;
  const args = [
    "-addr",
    ADDR,
    "-data",
    dataDir,
    "-token",
    daemonToken,
    "-retention-days",
    "90",
    "-task-concurrency",
    "2",
  ];

  logger("spawning daemon: " + bin + " (data: " + dataDir + ")");
  daemonProc = spawn(bin, args, { stdio: ["ignore", "pipe", "pipe"], windowsHide: true });
  daemonProc.stdout.on("data", (d) => {
    const text = d.toString();
    const m = text.match(/Web console bootstrap code \(one-time\):\s*(\S+)/);
    if (m) bootstrapCode = m[1];
    logger("[daemon] " + text.trim());
  });
  daemonProc.stderr.on("data", (d) => logger("[daemon] " + d.toString().trim()));
  daemonProc.on("exit", (code) => logger("daemon exited: " + code));

  for (let i = 0; i < 40; i++) {
    if (await fetchHealth(500)) {
      return { started: true, token: daemonToken, bootstrapCode };
    }
    await new Promise((r) => setTimeout(r, 250));
  }
  throw new Error("daemon 启动超时（" + DAEMON_URL + "）");
}

// 仅在「本壳自己拉起了 daemon」时才拉 connector：
// 若 daemon 已在运行，说明 launcher/start.ps1 已把 connector 起好，避免重复进程。
async function ensureConnectors(logger, token) {
  const connectBin = findBinary("AGETHUB_CONNECT_PATH", ["agenthub-connect.exe"]);
  if (!connectBin) {
    logger("connector 可执行文件未找到，跳过 opencode/hermes 常驻接入");
    return;
  }
  const specs = [
    {
      kind: "opencode",
      envKey: "AGENTHUB_OPENCODE_PATH",
      candidates: [
        "D:\\DevTools\\npm-global\\node_modules\\opencode-ai\\bin\\opencode.exe",
      ],
      args: ["acp"],
      msys: false,
    },
    {
      kind: "hermes",
      envKey: "AGENTHUB_HERMES_PATH",
      candidates: [path.join(process.env.LOCALAPPDATA || "", "hermes", "bin", "hermes-acp.exe")],
      args: [],
      msys: true,
    },
  ];

  for (const s of specs) {
    const exe = process.env[s.envKey] || s.candidates.find((p) => p && fs.existsSync(p));
    if (!exe) {
      logger(s.kind + ": CLI 未安装，跳过（可用 " + s.envKey + " 指定）");
      continue;
    }
    if (!fs.existsSync(exe)) {
      logger(s.kind + ": " + exe + " 不存在，跳过（可用 " + s.envKey + " 修正路径）");
      continue;
    }
    const args = [
      "-daemon",
      DAEMON_URL,
      "-token",
      token || "",
      "-agent-kind",
      s.kind,
      "--",
      exe,
      ...s.args,
    ];
    logger("spawning connector: " + s.kind + " → " + exe);
    const env = Object.assign({}, process.env);
    if (s.msys) env.MSYS_NO_PATHCONV = "1";
    const p = spawn(connectBin, args, { stdio: ["ignore", "pipe", "pipe"], windowsHide: true, env });
    p.stdout.on("data", (d) => logger("[" + s.kind + "] " + d.toString().trim()));
    p.stderr.on("data", (d) => logger("[" + s.kind + "] " + d.toString().trim()));
    p.on("exit", (code) => logger(s.kind + " connector exited: " + code));
    connectorProcs.push(p);
  }
}

function makeMainWindow() {
  const win = new BrowserWindow({
    width: 1440,
    height: 900,
    backgroundColor: "#0f1115",
    title: TITLE,
    icon: findIcon(),
    webPreferences: {
      contextIsolation: true,
      nodeIntegration: false,
      preload: path.join(__dirname, "preload.js"),
    },
  });
  mainWindow = win;
  win.on("closed", () => {
    if (mainWindow === win) mainWindow = null;
  });
  win.webContents.setWindowOpenHandler(({ url }) => {
    shell.openExternal(url); // 外链走系统浏览器
    return { action: "deny" };
  });
  return win;
}

// 本机模式：复用原有 bootstrap/daemon-token 登录流程。
function createLocalConsole(sessionToken, logger) {
  const win = makeMainWindow();
  win
    .loadURL(DAEMON_URL + "/")
    .then(async () => {
      // The console authenticates from sessionStorage (short-lived session).
      // Install the minted session, drop the old long-lived localStorage key,
      // then reload so the inline script sees it on startup.
      if (sessionToken) {
        try {
          await win.webContents.executeJavaScript(
            `try { sessionStorage.setItem(${JSON.stringify(SESSION_KEY)}, ${JSON.stringify(sessionToken)}); localStorage.removeItem("agenthub_token"); } catch (e) {} "ok"`
          );
          win.webContents.reload();
          return;
        } catch (e) {
          logger("install console session failed: " + e.message);
        }
      }
      // No credential: the console shows its login form; the one-time bootstrap
      // code is printed by the daemon console (see launcher output).
    })
    .catch((e) => logger("load local console failed: " + ((e && e.message) || e)));
  return win;
}

// 远程模式：与手机一致 relay 优先、直连兜底。页面拿到的是 remote entry；
// preload 的 AgentHubBridge.getPairSecret 会提供同一组 secret，console 自动配对。
async function openRemoteConsole(profile, logger) {
  const win = makeMainWindow();
  const failures = [];
  for (const candidate of candidateEntries(profile)) {
    try {
      await probeConsoleEntry(candidate.url);
      await win.loadURL(candidate.url);
      logger("remote console loaded via " + candidate.kind + ": " + candidate.url);
      return { ok: true, via: candidate.kind };
    } catch (e) {
      const why = describeNetworkError(e);
      failures.push(candidate.label + "：" + why);
      logger("remote entry failed via " + candidate.kind + ": " + why);
    }
  }
  if (!win.isDestroyed()) win.destroy();
  return {
    ok: false,
    error:
      "已保存的远程 Hub 当前不可达（" +
      failures.join("；") +
      "）。请检查网络或中继服务后重试，也可以粘贴新的配对内容。",
  };
}

function cleanup() {
  for (const p of connectorProcs) {
    try {
      p.kill();
    } catch (_) {}
  }
  connectorProcs.length = 0;
  if (daemonProc) {
    try {
      daemonProc.kill();
    } catch (_) {}
    daemonProc = null;
  }
}

const say = (m) => console.log("[" + TITLE + "] " + m);

// 以连接窗口内的粘贴表单连接远程 Hub：先真实校验一次配对，再保存并切到远程控制台。
function openConnectWindow(notice) {
  connectNotice = Object.assign(
    {
      mode: runtimeMode,
      hubID: activeRemote ? activeRemote.hubID : "",
      message: "",
      error: "",
    },
    notice || {}
  );
  if (connectWindow && !connectWindow.isDestroyed()) {
    if (!connectWindow.isVisible()) connectWindow.show();
    connectWindow.focus();
    connectWindow.webContents.send("agenthub:connect:notice", connectNotice);
    return;
  }
  connectWindow = new BrowserWindow({
    width: 780,
    height: 720,
    minWidth: 640,
    minHeight: 580,
    backgroundColor: "#0f1115",
    title: "连接远程 Hub · AgentTarmac",
    icon: findIcon(),
    webPreferences: {
      contextIsolation: true,
      nodeIntegration: false,
      preload: path.join(__dirname, "connect-preload.js"),
    },
  });
  connectWindow.setMenu(null);
  connectWindow.once("ready-to-show", () => {
    if (connectWindow && !connectWindow.isDestroyed()) connectWindow.show();
  });
  connectWindow.on("closed", () => {
    connectWindow = null;
  });
  connectWindow.loadFile(path.join(__dirname, "connect.html")).catch((e) => {
    say("load connect window failed: " + ((e && e.message) || e));
  });
}

let switching = false;

// 远程优先 relay，直连兜底；本机壳自己拉起的 daemon 在离开本机模式时回收。
async function switchToRemote(profile) {
  const oldMain = mainWindow;
  cleanup();
  runtimeMode = "remote";
  activeRemote = profile;
  const result = await openRemoteConsole(profile, say);
  if (!result.ok) {
    // 先开连接窗口，避免唯一旧窗口销毁触发 window-all-closed 退出。
    openConnectWindow({ error: result.error, mode: "remote", hubID: profile.hubID });
    if (oldMain && oldMain !== mainWindow && !oldMain.isDestroyed()) oldMain.destroy();
    return result;
  }
  if (oldMain && oldMain !== mainWindow && !oldMain.isDestroyed()) oldMain.destroy();
  return result;
}

async function switchToLocal() {
  const oldMain = mainWindow;
  const prevMode = runtimeMode;
  const prevRemote = activeRemote;
  cleanup();
  runtimeMode = "local";
  activeRemote = null;
  let sessionToken;
  try {
    const { started, token, bootstrapCode } = await ensureDaemon(say);
    if (started) await ensureConnectors(say, token);
    sessionToken = await mintConsoleSession(say, { bootstrapCode, daemonToken: token });
    createLocalConsole(sessionToken, say);
  } catch (e) {
    runtimeMode = prevMode;
    activeRemote = prevRemote;
    throw e;
  }
  if (oldMain && oldMain !== mainWindow && !oldMain.isDestroyed()) oldMain.destroy();
}

function beginSwitchToLocal() {
  if (switching) return Promise.resolve({ ok: false, error: "正在切换连接，请稍候…" });
  if (runtimeMode === "local") return Promise.resolve({ ok: true, alreadyLocal: true });
  switching = true;
  return (async () => {
    try {
      removeRemoteProfile();
      await switchToLocal();
      if (connectWindow && !connectWindow.isDestroyed()) connectWindow.close();
      return { ok: true };
    } catch (e) {
      const error = "无法启动本机 daemon：" + ((e && e.message) || e);
      say(error);
      if (connectWindow && !connectWindow.isDestroyed()) {
        connectWindow.webContents.send("agenthub:connect:notice", {
          mode: runtimeMode,
          hubID: activeRemote ? activeRemote.hubID : "",
          message: "",
          error,
        });
      }
      return { ok: false, error };
    } finally {
      switching = false;
    }
  })();
}

// 主进程与页面 preload 的同步桥：getPairSecret 必须是同步返回值。
// clearSecret/requestRescan 对应 console 的 handleRebind 流程（配对失效 → 重新扫码）。
ipcMain.on("agenthub:bridge", (event, name) => {
  try {
    if (name === "getPairSecret") {
      event.returnValue = runtimeMode === "remote" && activeRemote ? activeRemote.secret : "";
      return;
    }
    if (name === "clearSecret") {
      if (runtimeMode === "remote") {
        activeRemote = null;
        try {
          removeRemoteProfile();
        } catch (e) {
          say("remove remote profile failed: " + ((e && e.message) || e));
        }
      }
      event.returnValue = "";
      return;
    }
    if (name === "requestRescan") {
      event.returnValue = "";
      setImmediate(() =>
        openConnectWindow({
          mode: "remote",
          hubID: "",
          message: "配对已失效，请粘贴 Hub 刚生成的配对二维码内容。",
          error: "",
        })
      );
      return;
    }
    event.returnValue = "";
  } catch (e) {
    say("bridge call failed: " + ((e && e.message) || e));
    event.returnValue = "";
  }
});

// PC 端原生目录选择：供 Web console 的“工作目录”浏览按钮调用。
ipcMain.handle("tarmac:pick-directory", async () => {
  const { canceled, filePaths } = await dialog.showOpenDialog({
    properties: ["openDirectory", "createDirectory"],
    defaultPath: "",
  });
  return { canceled: !!canceled, filePaths };
});

ipcMain.handle("agenthub:connect:context", () => {
  return (
    connectNotice || {
      mode: runtimeMode,
      hubID: activeRemote ? activeRemote.hubID : "",
      message: "",
      error: "",
    }
  );
});

ipcMain.handle("agenthub:connect:submit", async (_event, raw) => {
  if (switching) return { ok: false, error: "正在切换连接，请稍候…" };
  let profile;
  try {
    profile = parsePairingPayload(String(raw || ""));
  } catch (e) {
    return { ok: false, error: (e && e.message) || String(e) };
  }
  const verified = await verifyRemoteProfile(profile);
  if (!verified.ok) return { ok: false, error: verified.error };
  try {
    saveRemoteProfile(profile);
  } catch (e) {
    return { ok: false, error: (e && e.message) || String(e) };
  }
  switching = true;
  // 不阻塞 IPC 响应：让界面先显示“正在连接”，随后切窗口。
  switchToRemote(profile)
    .then((result) => {
      if (result.ok) {
        if (connectWindow && !connectWindow.isDestroyed()) connectWindow.close();
      } else if (connectWindow && !connectWindow.isDestroyed()) {
        connectWindow.webContents.send("agenthub:connect:notice", {
          mode: "remote",
          hubID: profile.hubID,
          message: "",
          error: result.error,
        });
      }
    })
    .catch((e) => {
      const error = "切换远程控制台失败：" + ((e && e.message) || e);
      say(error);
      if (connectWindow && !connectWindow.isDestroyed()) {
        connectWindow.webContents.send("agenthub:connect:notice", {
          mode: "remote",
          hubID: profile.hubID,
          message: "",
          error,
        });
      }
    })
    .finally(() => {
      switching = false;
    });
  return { ok: true, hubID: profile.hubID, via: verified.via };
});

ipcMain.handle("agenthub:connect:use-local", () => beginSwitchToLocal());
ipcMain.handle("agenthub:connect:cancel", () => {
  if (connectWindow && !connectWindow.isDestroyed()) connectWindow.close();
  return { ok: true };
});

function buildApplicationMenu() {
  const template = [
    {
      label: "连接",
      submenu: [
        {
          label: "连接远程 Hub（与手机同步）…",
          click: () => openConnectWindow(),
        },
        {
          label: "回到本机 daemon（清除远程配对）",
          click: () => {
            if (runtimeMode === "local") {
              dialog.showMessageBox({
                type: "info",
                title: TITLE,
                message: "当前已经在本机直连模式。",
                detail: "如需查看手机正在使用的 Hub，请选择“连接远程 Hub（与手机同步）…”。",
              });
              return;
            }
            beginSwitchToLocal().then((result) => {
              if (!result.ok && !connectWindow) {
                dialog.showErrorBox(TITLE + " 无法切换到本机 daemon", result.error);
              }
            });
          },
        },
        { type: "separator" },
        { role: "quit", label: "退出" },
      ],
    },
    {
      label: "编辑",
      submenu: [
        { role: "undo", label: "撤销" },
        { role: "redo", label: "重做" },
        { type: "separator" },
        { role: "cut", label: "剪切" },
        { role: "copy", label: "复制" },
        { role: "paste", label: "粘贴" },
        { role: "selectAll", label: "全选" },
      ],
    },
    {
      label: "视图",
      submenu: [
        { role: "reload", label: "重新加载" },
        { role: "forceReload", label: "强制重新加载" },
        { role: "toggleDevTools", label: "开发者工具" },
        { type: "separator" },
        { role: "resetZoom", label: "实际大小" },
        { role: "zoomIn", label: "放大" },
        { role: "zoomOut", label: "缩小" },
        { type: "separator" },
        { role: "togglefullscreen", label: "全屏" },
      ],
    },
    {
      label: "窗口",
      submenu: [
        { role: "minimize", label: "最小化" },
        { role: "close", label: "关闭" },
      ],
    },
  ];
  Menu.setApplicationMenu(Menu.buildFromTemplate(template));
}

if (!app.requestSingleInstanceLock()) {
  app.quit();
} else {
  app.on("second-instance", (_event, argv) => {
    if (Array.isArray(argv) && argv.includes("--connect")) {
      openConnectWindow();
      return;
    }
    const win = mainWindow && !mainWindow.isDestroyed() ? mainWindow : BrowserWindow.getAllWindows()[0];
    if (win && !win.isDestroyed()) {
      if (win.isMinimized()) win.restore();
      win.show();
      win.focus();
    }
  });

  app.whenReady().then(async () => {
    buildApplicationMenu();
    try {
      const loaded = loadRemoteProfile();
      if (loaded.profile) {
        await switchToRemote(loaded.profile);
      } else if (loaded.error) {
        runtimeMode = "remote";
        activeRemote = null;
        openConnectWindow({ error: loaded.error, mode: "remote", hubID: "" });
      } else {
        await switchToLocal();
      }
      if (OPEN_CONNECT_ON_START) openConnectWindow();
    } catch (err) {
      dialog.showErrorBox(TITLE + " 启动失败", String((err && err.message) || err));
      app.quit();
    }
  });

  // 正常退出（菜单退出、关闭最后一个窗口、系统关机）都回收本壳拉起的子进程。
  app.on("before-quit", cleanup);
  process.on("exit", cleanup);

  app.on("window-all-closed", () => {
    cleanup();
    app.quit();
  });
}
