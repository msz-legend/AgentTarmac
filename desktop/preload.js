// AgentTarmac 桌面预加载脚本（PC 端原生能力桥）。
// contextIsolation 开启，nodeIntegration 关闭：只通过 contextBridge 暴露最小必要 API。
"use strict";

const { contextBridge, ipcRenderer } = require("electron");

// Web console 的配对桥：getPairSecret 被 console 同步调用，因此必须 sendSync。
// 页面拿到 secret 后自己请求 /api/auth/pair；token 仍由页面持有，preload 不缓存任何凭据。
contextBridge.exposeInMainWorld("AgentHubBridge", {
  getPairSecret: () => {
    try {
      return String(ipcRenderer.sendSync("agenthub:bridge", "getPairSecret") || "");
    } catch (_) {
      return "";
    }
  },
  clearSecret: () => {
    try {
      ipcRenderer.sendSync("agenthub:bridge", "clearSecret");
    } catch (_) {}
  },
  requestRescan: () => {
    try {
      ipcRenderer.sendSync("agenthub:bridge", "requestRescan");
    } catch (_) {}
  },
});

// 原生目录选择：调用 Electron dialog.showOpenDialog({properties:["openDirectory"]})
contextBridge.exposeInMainWorld("tarmac", {
  pickDirectory: async () => {
    const { canceled, filePaths } = await ipcRenderer.invoke("tarmac:pick-directory");
    if (canceled) return null;
    return filePaths[0] || null;
  },
});
