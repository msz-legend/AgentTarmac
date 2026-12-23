package com.agenttarmac.console;

import org.json.JSONException;
import org.json.JSONObject;

/** QR data shape: {v:1, entry:{relay?,direct?}, hubID, secret}。 */
final class PairingQR {

    static final class ParseException extends Exception {
        ParseException(String message) {
            super(message);
        }
    }

    private PairingQR() {
    }

    /**
     * #11: lenient parse with field-level errors. Input is normalised first
     * (PairingText.normalize), then every required field is checked in order so
     * the message names exactly what is missing or malformed.
     */
    static PairingStore.Pairing parse(String raw) throws ParseException {
        String json = PairingText.normalize(raw);
        if (json.isEmpty()) {
            throw new ParseException("内容为空：请粘贴二维码内容（JSON）");
        }
        if (!json.startsWith("{")) {
            throw new ParseException(PairingText.looksLikeUrl(json)
                    ? "这是入口地址，不是二维码内容：还需要 hubID 与 secret，请粘贴完整 QR JSON"
                    : "不是 JSON：请粘贴以 { 开头的二维码内容");
        }
        JSONObject root;
        try {
            root = new JSONObject(json);
        } catch (JSONException e) {
            throw new ParseException("JSON 语法错误：" + e.getMessage());
        }
        if (!root.has("v")) {
            throw new ParseException("缺少版本字段 v（当前版本应为 1）");
        }
        int version = root.optInt("v", -1);
        if (version != 1) {
            throw new ParseException("不支持的二维码版本 v=" + root.opt("v"));
        }
        String hubID = root.optString("hubID", "").trim();
        if (hubID.isEmpty()) {
            throw new ParseException("缺少 hubID");
        }
        String secret = root.optString("secret", "").trim();
        if (secret.isEmpty()) {
            throw new ParseException("缺少 secret");
        }
        // #23: the daemon owns the secret length (48 hex today) - don't pin 64.
        if (!PairingText.looksLikeSecret(secret)) {
            throw new ParseException("secret 格式不对：应为 32-128 位（偶数位）十六进制字符串（当前 " + secret.length() + " 位）");
        }
        JSONObject entry = root.optJSONObject("entry");
        String relay = "";
        String direct = "";
        if (entry != null) {
            relay = entry.optString("relay", "").trim();
            direct = entry.optString("direct", "").trim();
        } else if (root.opt("entry") instanceof String) {
            // Lenient: entry given as a bare URL string.
            direct = ((String) root.opt("entry")).trim();
        }
        if (relay.isEmpty() && direct.isEmpty()) {
            throw new ParseException("缺少入口地址：entry 需要 relay 或 direct");
        }
        if (!relay.isEmpty() && !isHttpUrl(relay)) {
            throw new ParseException("entry.relay 不是 http(s) 地址：" + relay);
        }
        if (!direct.isEmpty() && !isHttpUrl(direct)) {
            throw new ParseException("entry.direct 不是 http(s) 地址：" + direct);
        }
        return new PairingStore.Pairing(hubID, relay, direct, secret);
    }

    private static boolean isHttpUrl(String value) {
        String v = value.toLowerCase(java.util.Locale.ROOT);
        return v.startsWith("http://") || v.startsWith("https://");
    }
}
