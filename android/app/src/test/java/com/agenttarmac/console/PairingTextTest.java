package com.agenttarmac.console;

import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertFalse;
import static org.junit.Assert.assertTrue;

import org.junit.Test;

/** #11: lenient normalisation of pasted pairing payloads. */
public class PairingTextTest {

    private static final String JSON =
            "{\"v\":1,\"entry\":{\"direct\":\"http://10.0.0.2:8787\"},\"hubID\":\"h\",\"secret\":\"s\"}";

    @Test
    public void plainJsonIsUnchanged() {
        assertEquals(JSON, PairingText.normalize(JSON));
    }

    @Test
    public void stripsWhitespaceAndBom() {
        assertEquals(JSON, PairingText.normalize("\uFEFF  \n" + JSON + "\n\t "));
    }

    @Test
    public void stripsMarkdownFences() {
        assertEquals(JSON, PairingText.normalize("```json\n" + JSON + "\n```"));
        assertEquals(JSON, PairingText.normalize("```\n" + JSON + "\n```"));
    }

    @Test
    public void stripsSurroundingQuotes() {
        assertEquals(JSON, PairingText.normalize("\"" + JSON + "\""));
        assertEquals(JSON, PairingText.normalize("'" + JSON + "'"));
    }

    @Test
    public void keepsJsonInsideProse() {
        assertEquals(JSON, PairingText.normalize("扫码绑定：" + JSON + " 谢谢"));
    }

    @Test
    public void emptyAndNull() {
        assertEquals("", PairingText.normalize(null));
        assertEquals("", PairingText.normalize("   "));
    }

    @Test
    public void detectsBareUrl() {
        assertTrue(PairingText.looksLikeUrl("http://10.0.0.2:8787"));
        assertTrue(PairingText.looksLikeUrl(" HTTPS://hub.example "));
        assertFalse(PairingText.looksLikeUrl(JSON));
        assertFalse(PairingText.looksLikeUrl(null));
    }

    /** #23: the daemon's 48-hex secret must be accepted, not only 64. */
    @Test
    public void acceptsDaemonSecretLengths() {
        String hex48 = "333f479e5aecc6a881dd8790cba7925cec12132eeeb49af9";
        String hex64 = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef";
        assertTrue(PairingText.looksLikeSecret(hex48));
        assertTrue(PairingText.looksLikeSecret(hex64));
        assertTrue(PairingText.looksLikeSecret("  " + hex48 + " "));
        assertFalse(PairingText.looksLikeSecret("s"));
        assertFalse(PairingText.looksLikeSecret(hex48.substring(1)));
        assertFalse(PairingText.looksLikeSecret(hex64 + "0"));
        assertFalse(PairingText.looksLikeSecret("zz3456789abcdef0123456789abcdef0123"));
        assertFalse(PairingText.looksLikeSecret(null));
    }
}
