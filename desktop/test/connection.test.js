// 配对二维码 JSON 的解析/入口选择单测（node --test，无需 Electron）。
"use strict";

const test = require("node:test");
const assert = require("node:assert/strict");
const { parsePairingPayload, candidateEntries } = require("../connection");

const HUB = "c43bc5c0-2150-4a30-bf66-88e252efe417";
const SECRET = "test-secret-0123456789";
const RELAY = "https://relay.example/" + HUB + "/";
const DIRECT = "http://192.168.1.10:8799/";

function payload(over) {
  return JSON.stringify(
    Object.assign(
      { v: 1, hubID: HUB, secret: SECRET, entry: { relay: RELAY, direct: DIRECT }, issuedAt: 1 },
      over || {}
    )
  );
}

test("解析完整二维码：保留两个入口，relay 在前、直连兜底", () => {
  const p = parsePairingPayload("  " + payload() + "\n");
  assert.equal(p.v, 1);
  assert.equal(p.hubID, HUB);
  assert.equal(p.secret, SECRET);
  assert.deepEqual(p.entry, { relay: RELAY, direct: DIRECT });
  assert.deepEqual(candidateEntries(p), [
    { kind: "relay", label: "relay", url: RELAY },
    { kind: "direct", label: "直连", url: DIRECT },
  ]);
});

test("入口路径自动补尾部斜杠（relay 带 hubID、直连根路径）", () => {
  const p = parsePairingPayload(
    payload({ entry: { relay: RELAY.slice(0, -1), direct: "http://127.0.0.1:8799" } })
  );
  assert.equal(p.entry.relay, RELAY);
  assert.equal(p.entry.direct, "http://127.0.0.1:8799/");
});

test("仅 relay 或仅直连的二维码也可用", () => {
  const relayOnly = parsePairingPayload(payload({ entry: { relay: RELAY } }));
  assert.deepEqual(
    candidateEntries(relayOnly).map((x) => x.kind),
    ["relay"]
  );
  const directOnly = parsePairingPayload(payload({ entry: { direct: DIRECT, relay: "" } }));
  assert.deepEqual(
    candidateEntries(directOnly).map((x) => x.kind),
    ["direct"]
  );
});

test("候选入口去重", () => {
  assert.equal(
    candidateEntries({ entry: { relay: RELAY, direct: RELAY } }).length,
    1
  );
});

for (const [name, raw] of [
  ["空内容", "   "],
  ["非 JSON", "hello"],
  ["JSON 数组", "[]"],
  ["版本不支持", payload({ v: 2 })],
  ["缺 hubID", payload({ hubID: "" })],
  ["hubID 非 UUID 形状", payload({ hubID: "x" })],
  ["缺 secret", payload({ secret: "" })],
  ["secret 带空白", payload({ secret: "a b" })],
  ["缺 entry", payload({ entry: null })],
  ["入口为空", payload({ entry: {} })],
  ["relay 协议非法", payload({ entry: { relay: "wss://relay.example/" + HUB + "/" } })],
  ["direct 协议非法", payload({ entry: { direct: "file:///C:/temp/" } })],
  ["relay 路径不是 hubID", payload({ entry: { relay: "https://relay.example/other/" } })],
  ["direct 带子路径", payload({ entry: { direct: "http://127.0.0.1:8799/abc/" } })],
  ["入口带账号", payload({ entry: { direct: "http://u:p@127.0.0.1:8799/" } })],
  ["入口带查询参数", payload({ entry: { direct: "http://127.0.0.1:8799/?x=1" } })],
  ["入口带锚点", payload({ entry: { relay: RELAY + "#x" } })],
  ["入口不是 URL", payload({ entry: { direct: "not a url" } })],
  ["内容超过上限", payload({ extra: "x".repeat(70 * 1024) })],
]) {
  test("拒绝：" + name, () => {
    assert.throws(() => parsePairingPayload(raw), /./);
  });
}
