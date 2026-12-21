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

    static PairingStore.Pairing parse(String json) throws ParseException {
        try {
            JSONObject root = new JSONObject(json);
            int version = root.getInt("v");
            if (version != 1) {
                throw new ParseException("不支持的二维码版本 v=" + version);
            }
            String hubID = root.getString("hubID").trim();
            String secret = root.getString("secret");
            if (hubID.isEmpty() || secret.isEmpty()) {
                throw new ParseException("二维码缺少 hubID 或 secret");
            }
            JSONObject entry = root.optJSONObject("entry");
            String relay = entry == null ? "" : entry.optString("relay", "").trim();
            String direct = entry == null ? "" : entry.optString("direct", "").trim();
            if (relay.isEmpty() && direct.isEmpty()) {
                throw new ParseException("二维码缺少入口地址");
            }
            return new PairingStore.Pairing(hubID, relay, direct, secret);
        } catch (JSONException e) {
            throw new ParseException("二维码不是合法 JSON: " + e.getMessage());
        }
    }
}
