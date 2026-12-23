package com.agenttarmac.console;

/**
 * #11: lenient clean-up of pasted pairing payloads.
 *
 * People copy QR content out of chats, notes and terminals, so the raw text
 * often carries a BOM, markdown fences, quotes or chatty prose around the JSON.
 * This class only normalises text; it never parses JSON (that keeps it
 * unit-testable on the JVM without an org.json implementation).
 */
final class PairingText {

    private PairingText() {
    }

    /** Returns the JSON-ish core of {@code raw}: trimmed, unfenced, unquoted. */
    static String normalize(String raw) {
        if (raw == null) return "";
        String s = raw.replace("\uFEFF", "").trim();
        if (s.isEmpty()) return s;
        // ```json ... ``` fences
        if (s.startsWith("```")) {
            int nl = s.indexOf('\n');
            if (nl >= 0) s = s.substring(nl + 1);
            int end = s.lastIndexOf("```");
            if (end >= 0) s = s.substring(0, end);
            s = s.trim();
        }
        // Surrounding quotes/backticks (one layer) as left by shell copy-paste.
        while (s.length() >= 2) {
            char first = s.charAt(0);
            char last = s.charAt(s.length() - 1);
            boolean quoted = (first == '"' && last == '"')
                    || (first == '\'' && last == '\'')
                    || (first == '`' && last == '`');
            if (!quoted) break;
            s = s.substring(1, s.length() - 1).trim();
        }
        // Prose around the object: keep from the first { to the last }.
        int start = s.indexOf('{');
        int end = s.lastIndexOf('}');
        if (start >= 0 && end > start) {
            s = s.substring(start, end + 1);
        }
        return s.trim();
    }

    /**
     * #23: the daemon mints the secret (currently 24 random bytes = 48 hex),
     * so the app must not pin one exact length: accept any even-looking hex
     * token of 32-128 chars and let the daemon reject a wrong secret.
     */
    static boolean looksLikeSecret(String raw) {
        if (raw == null) return false;
        return raw.trim().matches("([0-9a-fA-F]{2}){16,64}");
    }

    /** True when the text looks like a bare entry URL rather than QR JSON. */
    static boolean looksLikeUrl(String raw) {
        if (raw == null) return false;
        String s = raw.trim().toLowerCase(java.util.Locale.ROOT);
        return s.startsWith("http://") || s.startsWith("https://");
    }
}
