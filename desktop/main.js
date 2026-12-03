// AgentTarmac 原生桌面壳（决策 D）：Electron 主进程。
// 职责：
//   1. 确保 daemon 在 127.0.0.1:8799 运行（不在则用与 launcher/start.ps1 完全一致的参数拉起）；
//   2. 若由本壳拉起 daemon，则一并拉起 opencode/hermes 常驻 connector（四端会话可用）；
//   3. 打开原生窗口加载控制台：本壳自拉的 daemon 会在 stdout 打印一次性引导码，
//      壳用它经 /api/auth/session 换取 8h console 会话；读到 daemon token（legacy
//      文件 / env）时改走 /api/auth/refresh。会话写入 sessionStorage["agenthub.token"]，
//      与 Web 端一致；两者都不可用时回落到登录表单（引导码见 daemon 控制台）。
//      控制台不再接收长期 token，浏览器侧不落盘任何长期凭据。
"use strict";

const { app, BrowserWindow, shell, dialog, ipcMain } = require("electron");
const { spawn } = require("child_process");
const crypto = require("crypto");
const fs = require("fs");
const http = require("http");
const path = require("path");

const DAEMON_URL = (process.env.AGENTHUB_DAEMON_URL || "http://127.0.0.1:8799").replace(/\/+$/, "");
const ADDR = DAEMON_URL.replace(/^https?:\/\//, "");
const SESSION_KEY = "agenthub.token"; // 与 internal/server/web/index.html 的 storeSession 一致
const TITLE = "AgentTarmac";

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
  const hookBin = findBinary("HUB_HOOK_PATH", ["hub-hook.exe"]);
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
  if (hookBin) args.push("-hook-path", hookBin);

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

function createWindow(sessionToken, logger) {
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
  win.webContents.setWindowOpenHandler(({ url }) => {
    shell.openExternal(url); // 外链走系统浏览器
    return { action: "deny" };
  });
  win.loadURL(DAEMON_URL + "/").then(async () => {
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
  });
  return win;
}

function cleanup() {
  for (const p of connectorProcs) {
    try {
      p.kill();
    } catch (_) {}
  }
  if (daemonProc) {
    try {
      daemonProc.kill();
    } catch (_) {}
  }
}

// PC 端原生目录选择：供 Web console 的“工作目录”浏览按钮调用。
ipcMain.handle("tarmac:pick-directory", async () => {
  const { canceled, filePaths } = await dialog.showOpenDialog({
    properties: ["openDirectory", "createDirectory"],
    defaultPath: "",
  });
  return { canceled: !!canceled, filePaths };
});

if (!app.requestSingleInstanceLock()) {
  app.quit();
} else {
  app.on("second-instance", () => {
    const win = BrowserWindow.getAllWindows()[0];
    if (win) {
      if (win.isMinimized()) win.restore();
      win.focus();
    }
  });

  app.whenReady().then(async () => {
    const logger = (m) => console.log("[" + TITLE + "] " + m);
    try {
      const { started, token, bootstrapCode } = await ensureDaemon(logger);
      if (started) await ensureConnectors(logger, token);
      const sessionToken = await mintConsoleSession(logger, { bootstrapCode, daemonToken: token });
      createWindow(sessionToken, logger);
    } catch (err) {
      dialog.showErrorBox(TITLE + " 启动失败", String((err && err.message) || err));
      app.quit();
    }
  });

  app.on("window-all-closed", () => {
    cleanup();
    app.quit();
  });
}
