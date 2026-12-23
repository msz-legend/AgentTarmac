// 连接窗口的预加载桥：只暴露连接所需的四个动作，凭据校验与落盘都在主进程。
"use strict";

const { contextBridge, ipcRenderer } = require("electron");

contextBridge.exposeInMainWorld("agentHubConnect", {
  context: () => ipcRenderer.invoke("agenthub:connect:context"),
  submit: (text) => ipcRenderer.invoke("agenthub:connect:submit", String(text || "")),
  useLocal: () => ipcRenderer.invoke("agenthub:connect:use-local"),
  cancel: () => ipcRenderer.invoke("agenthub:connect:cancel"),
  onNotice: (callback) => {
    const listener = (_event, notice) => {
      try {
        callback(notice || {});
      } catch (_) {}
    };
    ipcRenderer.on("agenthub:connect:notice", listener);
    return () => ipcRenderer.removeListener("agenthub:connect:notice", listener);
  },
});
