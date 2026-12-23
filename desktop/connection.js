// 配对二维码内容的解析与入口选择（无 Electron 依赖，便于单测复用）。
//
// 二维码由 daemon 的 GET /api/pairing/qr 生成，形状：
//   { v: 1, hubID: "<uuid>", secret: "...", entry: { relay?: "...", direct?: "..." }, ... }
// 手机端 PairingQR.parse 接受同样的形状；桌面端粘贴的是同一段 JSON。
"use strict";

const MAX_PAYLOAD_CHARS = 64 * 1024;

function normalizeEntryUrl(raw, kind, hubID) {
  const text = String(raw || "").trim();
  if (!text) return "";
  let url;
  try {
    url = new URL(text);
  } catch (_) {
    throw new Error((kind === "relay" ? "relay" : "直连") + "入口不是合法的 URL");
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") {
    throw new Error((kind === "relay" ? "relay" : "直连") + "入口只支持 http/https");
  }
  if (url.username || url.password) {
    throw new Error("入口 URL 不应包含用户名或密码");
  }
  if (url.search || url.hash) {
    throw new Error("入口 URL 不应包含查询参数或锚点");
  }
  if (!url.pathname.endsWith("/")) url.pathname += "/";
  if (kind === "relay") {
    // 控制台靠 location.pathname 的 /<hubID>/ 前缀识别 relay 入口；
    // 路径不对会请求到错误 origin，因此这里先明确拒绝。
    if (url.pathname !== "/" + hubID + "/") {
      throw new Error("relay 入口的路径应为 /<hubID>/，请使用 Hub 刚生成的完整二维码内容");
    }
  } else if (url.pathname !== "/") {
    throw new Error("直连入口应为 daemon 根地址（例如 http://127.0.0.1:8799/）");
  }
  return url.toString();
}

/**
 * 解析并校验配对二维码内容。失败抛 Error，message 可直接显示给用户。
 * @param {string} raw
 * @returns {{v: number, hubID: string, secret: string, entry: {relay: string, direct: string}}}
 */
function parsePairingPayload(raw) {
  if (typeof raw !== "string" || !raw.trim()) {
    throw new Error("请粘贴 Hub 生成的配对二维码内容（JSON）");
  }
  if (raw.length > MAX_PAYLOAD_CHARS) {
    throw new Error("配对内容过长，请确认只粘贴了二维码里的 JSON 文本");
  }
  let root;
  try {
    root = JSON.parse(raw.trim());
  } catch (_) {
    throw new Error("配对内容不是合法 JSON，请重新复制完整的二维码文本");
  }
  if (!root || typeof root !== "object" || Array.isArray(root)) {
    throw new Error("配对内容格式不正确：应为包含 hubID / secret / entry 的 JSON 对象");
  }
  if (root.v !== 1) {
    throw new Error("不支持的配对版本 v=" + String(root.v) + "（当前仅支持 v=1）");
  }
  const hubID = typeof root.hubID === "string" ? root.hubID.trim() : "";
  if (!hubID) throw new Error("配对内容缺少 hubID");
  if (!/^[0-9a-fA-F-]{36}$/.test(hubID) || !hubID.includes("-")) {
    throw new Error("配对内容里的 hubID 格式不正确");
  }
  const secret = typeof root.secret === "string" ? root.secret.trim() : "";
  if (!secret) throw new Error("配对内容缺少 secret");
  if (secret.length > 4096 || /\s/.test(secret)) {
    throw new Error("配对内容里的 secret 格式不正确");
  }
  const entry = root.entry && typeof root.entry === "object" ? root.entry : {};
  const relay = normalizeEntryUrl(entry.relay, "relay", hubID);
  const direct = normalizeEntryUrl(entry.direct, "direct", hubID);
  if (!relay && !direct) {
    throw new Error("配对内容缺少入口地址（entry.relay 或 entry.direct）");
  }
  return { v: 1, hubID, secret, entry: { relay, direct } };
}

/**
 * 入口优先级与手机一致：relay 优先，直连兜底；去重并只返回非空项。
 * @returns {{kind: "relay"|"direct", label: string, url: string}[]}
 */
function candidateEntries(connection) {
  const out = [];
  const seen = new Set();
  const list = [
    ["relay", "relay", connection && connection.entry && connection.entry.relay],
    ["direct", "直连", connection && connection.entry && connection.entry.direct],
  ];
  for (const [kind, label, raw] of list) {
    const url = String(raw || "");
    if (!url || seen.has(url)) continue;
    seen.add(url);
    out.push({ kind, label, url });
  }
  return out;
}

module.exports = { parsePairingPayload, candidateEntries };
