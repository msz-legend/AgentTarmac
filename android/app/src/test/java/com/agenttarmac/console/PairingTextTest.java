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
}
