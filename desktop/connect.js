// 连接窗口渲染逻辑：只负责收集输入与展示主进程返回的状态，不接触凭据存储。
"use strict";

(function () {
  const $ = (id) => document.getElementById(id);
  const payload = $("payload");
  const banner = $("banner");
  const submitBtn = $("submitBtn");
  const localBtn = $("localBtn");
  const cancelBtn = $("cancelBtn");
  const modeBadge = $("modeBadge");
  const api = window.agentHubConnect;
  let busy = false;

  function showBanner(kind, text) {
    banner.className = "banner" + (kind ? " " + kind : "");
    banner.textContent = text || "";
  }

  function renderBadge(notice) {
    if (notice.mode === "remote" && notice.hubID) {
      modeBadge.textContent = "当前：远程 Hub " + String(notice.hubID).slice(0, 8) + "…";
      modeBadge.title = String(notice.hubID);
    } else if (notice.mode === "local") {
      modeBadge.textContent = "当前：本机 AgentTarmac";
      modeBadge.title = "";
    } else {
      modeBadge.textContent = "当前：未连接远程 Hub";
      modeBadge.title = "";
    }
  }

  function renderNotice(notice) {
    notice = notice || {};
    renderBadge(notice);
    if (notice.error) {
      showBanner("error", notice.error);
    } else if (notice.message) {
      showBanner("warn", notice.message);
    } else if (notice.mode === "remote" && notice.hubID) {
      showBanner("info", "当前已连接这个远程 Hub。粘贴新的配对内容可以替换它。");
    } else {
      showBanner("", "");
    }
  }

  function setBusy(nextBusy, label) {
    busy = !!nextBusy;
    submitBtn.disabled = busy;
    localBtn.disabled = busy;
    payload.disabled = busy;
    submitBtn.textContent = busy ? label || "正在连接…" : "验证并连接";
  }

  submitBtn.addEventListener("click", async () => {
    if (busy) return;
    const text = payload.value.trim();
    if (!text) {
      showBanner("error", "请先粘贴 Hub 配对二维码中的文本内容。");
      payload.focus();
      return;
    }
    setBusy(true, "正在验证配对…");
    showBanner("info", "正在校验配对信息并检查 Hub 是否可达…");
    let result;
    try {
      result = await api.submit(text);
    } catch (e) {
      result = { ok: false, error: String((e && e.message) || e) };
    }
    if (!result || !result.ok) {
      setBusy(false);
      showBanner("error", (result && result.error) || "连接失败，请重试。");
      return;
    }
    showBanner("info", "配对成功，正在连接 Hub…");
    submitBtn.textContent = "正在打开控制台…";
  });

  localBtn.addEventListener("click", async () => {
    if (busy) return;
    setBusy(true, "正在启动本机 AgentTarmac…");
    showBanner("info", "正在清除远程配对并启动本机 daemon…");
    let result;
    try {
      result = await api.useLocal();
    } catch (e) {
      result = { ok: false, error: String((e && e.message) || e) };
    }
    if (!result || !result.ok) {
      setBusy(false);
      showBanner("error", (result && result.error) || "无法切换到本机模式。");
      return;
    }
    showBanner("info", "正在打开本机控制台…");
    submitBtn.textContent = "正在打开控制台…";
  });

  cancelBtn.addEventListener("click", () => {
    if (!busy) api.cancel();
  });

  // 主进程在切换失败时会推一条新的 notice；成功后窗口会直接关闭。
  api.onNotice((notice) => {
    setBusy(false);
    renderNotice(notice);
  });

  window.addEventListener("keydown", (event) => {
    if (event.key === "Escape" && !busy) api.cancel();
  });

  api
    .context()
    .then(renderNotice)
    .catch((e) => showBanner("error", "读取连接状态失败：" + ((e && e.message) || e)));
})();
