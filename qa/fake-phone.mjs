#!/usr/bin/env node
// #23: a fake phone for testing the pairing protocol without hardware.
//
// It mirrors what the Android thin client does (PairingText.normalize +
// PairingQR field checks + the pair/rebind HTTP flow), so the whole phone path
// can be exercised on a PC.
//
// Usage:
//   node qa/fake-phone.mjs parse '<qr text>'             validate a QR payload
//   node qa/fake-phone.mjs pair <hubUrl> <apiToken> [--rebind]
//
// <hubUrl> is the daemon's base URL, e.g. http://127.0.0.1:8799 (or a relay
// entry like http://relay.example/abcd1234/). <apiToken> is the daemon token
// used to fetch the QR (the phone itself never needs it).
"use strict";

const HEX_SECRET = /^([0-9a-fA-F]{2}){16,64}$/; // daemon mints 48 hex today; accept even hex 32-128

// Same normalization as android PairingText.normalize.
function normalize(raw) {
  let s = String(raw == null ? "" : raw).replace(/^\uFEFF/, "").trim();
  s = s.replace(/^["'`]+|["'`]+$/g, "").trim();
  const fence = s.match(/```(?:[a-zA-Z0-9_-]+)?\s*([\s\S]*?)```/);
  if (fence) s = fence[1].trim();
  const first = s.indexOf("{");
  const last = s.lastIndexOf("}");
  if (first >= 0 && last > first) s = s.slice(first, last + 1);
  return s;
}

// Same field checks as android PairingQR.parse (returns the payload or throws).
function parseQR(raw) {
  const text = normalize(raw);
  if (!text) throw new Error("二维码内容为空");
  if (/^https?:\/\//i.test(text)) throw new Error("这是入口地址，不是二维码内容：请扫描 daemon 控制台「配对」页的二维码");
  let p;
  try { p = JSON.parse(text); } catch (e) { throw new Error("二维码解析失败：不是合法 JSON"); }
  if (p.v !== 1) throw new Error("二维码版本不支持：v=" + p.v);
  if (!p.hubID) throw new Error("缺少 hubID");
  if (!p.secret) throw new Error("缺少 secret");
  if (!HEX_SECRET.test(String(p.secret).trim())) throw new Error("secret 格式不对：应为 32-128 位（偶数位）十六进制");
  const entry = p.entry || {};
  const relay = typeof entry === "string" ? "" : entry.relay;
  const direct = typeof entry === "string" ? entry : entry.direct;
  if (!relay && !direct) throw new Error("缺少入口地址：entry.relay / entry.direct 至少一个");
  for (const [name, url] of [["relay", relay], ["direct", direct]]) {
    if (url && !/^https?:\/\//i.test(url)) throw new Error("entry." + name + " 不是 http(s) 地址：" + url);
  }
  return { hubID: p.hubID, secret: p.secret, relay: relay || "", direct: direct || "", raw: p };
}

async function jsonFetch(url, opts) {
  const r = await fetch(url, opts);
  let body = null;
  try { body = await r.json(); } catch (e) {}
  return { status: r.status, ok: r.ok, body };
}

async function pair(hubUrl, apiToken, rebind) {
  const base = hubUrl.replace(/\/+$/, "");
  const auth = { Authorization: "Bearer " + apiToken };

  const qr = await jsonFetch(base + "/api/pairing/qr", { headers: auth });
  if (!qr.ok) throw new Error("GET /api/pairing/qr = " + qr.status + " " + JSON.stringify(qr.body));
  const parsed = parseQR(JSON.stringify(qr.body));
  console.log("QR ok: hubID=" + parsed.hubID + " relay=" + (parsed.relay || "-") + " direct=" + (parsed.direct || "-"));

  const first = await jsonFetch(base + "/api/auth/pair", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ secret: parsed.secret }),
  });
  if (!first.ok || !first.body || !first.body.token) {
    throw new Error("pair = " + first.status + " " + JSON.stringify(first.body));
  }
  const session = first.body.token;
  console.log("paired: hubID=" + first.body.hubID + " token=" + session.slice(0, 8) + "…");

  const agents = await jsonFetch(base + "/api/agents", { headers: { Authorization: "Bearer " + session } });
  if (!agents.ok) throw new Error("GET /api/agents as paired phone = " + agents.status);
  const kinds = ((agents.body && agents.body.agents) || []).map(a => a.kind);
  console.log("session works: agents=" + (kinds.join(",") || "-"));

  if (!rebind) return;
  const rb = await jsonFetch(base + "/api/pairing/rebind", {
    method: "POST", headers: Object.assign({ "Content-Type": "application/json" }, { Authorization: "Bearer " + session }),
    body: JSON.stringify({ reason: "fake-phone" }),
  });
  if (!rb.ok) throw new Error("rebind = " + rb.status + " " + JSON.stringify(rb.body));
  const old = await jsonFetch(base + "/api/auth/pair", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ secret: parsed.secret }),
  });
  if (old.status !== 401 || !old.body || old.body.code !== "rebound") {
    throw new Error("old secret after rebind = " + old.status + " " + JSON.stringify(old.body) + " (want 401 rebound)");
  }
  const fresh = await jsonFetch(base + "/api/auth/pair", {
    method: "POST", headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ secret: rb.body.secret }),
  });
  if (!fresh.ok) throw new Error("new secret pair = " + fresh.status);
  console.log("rebind ok: old secret 401 rebound, new secret pairs");
}

async function main() {
  const [cmd, ...args] = process.argv.slice(2);
  if (cmd === "parse") {
    const text = args.join(" ");
    try { console.log("parse ok: " + JSON.stringify(parseQR(text))); }
    catch (e) { console.log("parse failed: " + e.message); process.exitCode = 2; }
    return;
  }
  if (cmd === "pair") {
    const hub = args.find(a => !a.startsWith("--"));
    const token = args.filter(a => !a.startsWith("--"))[1];
    if (!hub || !token) {
      console.error("usage: node qa/fake-phone.mjs pair <hubUrl> <apiToken> [--rebind]");
      process.exitCode = 1;
      return;
    }
    await pair(hub, token, args.includes("--rebind"));
    return;
  }
  console.error("usage: node qa/fake-phone.mjs parse '<qr text>' | pair <hubUrl> <apiToken> [--rebind]");
  process.exitCode = 1;
}

main().catch(e => { console.error("fake-phone: " + e.message); process.exitCode = 1; });
