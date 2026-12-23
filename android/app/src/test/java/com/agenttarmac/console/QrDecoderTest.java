package com.agenttarmac.console;

import static org.junit.Assert.assertArrayEquals;
import static org.junit.Assert.assertEquals;
import static org.junit.Assert.assertNull;

import com.google.zxing.BarcodeFormat;
import com.google.zxing.EncodeHintType;
import com.google.zxing.WriterException;
import com.google.zxing.common.BitMatrix;
import com.google.zxing.oned.Code128Writer;
import com.google.zxing.qrcode.QRCodeWriter;

import org.junit.Test;

import java.util.Arrays;
import java.util.EnumMap;
import java.util.Map;

public class QrDecoderTest {

    private static final String PAYLOAD = "{\"v\":1,\"hubID\":\"7f3c5d0e-0000-4000-8000-000000000001\","
            + "\"entry\":{\"direct\":\"http://127.0.0.1:18811/\",\"relay\":\"\"},"
            + "\"secret\":\"test-secret-not-real\",\"issuedAt\":\"2026-12-23T00:00:00Z\"}";
    private static final int WIDTH = 360;
    private static final int HEIGHT = 400;

    @Test
    public void decodeYuvUprightQrCode() throws Exception {
        int[] rgb = qrRgb(PAYLOAD, WIDTH, HEIGHT, 300);
        assertEquals(PAYLOAD, QrDecoder.decodeYuv(luminance(rgb), WIDTH, HEIGHT, 0));
    }

    @Test
    public void decodeYuvUndoesSensorRotation() throws Exception {
        byte[] upright = luminance(qrRgb(PAYLOAD, WIDTH, HEIGHT, 300));
        for (int sensorRotation : new int[] {90, 180, 270}) {
            byte[] sensor = QrDecoder.rotateLuminance(upright, WIDTH, HEIGHT, sensorRotation);
            boolean quarterTurn = sensorRotation == 90 || sensorRotation == 270;
            int sensorWidth = quarterTurn ? HEIGHT : WIDTH;
            int sensorHeight = quarterTurn ? WIDTH : HEIGHT;
            int displayRotation = (360 - sensorRotation) % 360;
            assertEquals("sensor rotation " + sensorRotation,
                    PAYLOAD, QrDecoder.decodeYuv(sensor, sensorWidth, sensorHeight, displayRotation));
        }
    }

    @Test
    public void decodeYuvAcceptsNegativeEquivalentRotation() throws Exception {
        byte[] upright = luminance(qrRgb(PAYLOAD, WIDTH, HEIGHT, 300));
        byte[] sensor = QrDecoder.rotateLuminance(upright, WIDTH, HEIGHT, 270);
        assertEquals(PAYLOAD, QrDecoder.decodeYuv(sensor, HEIGHT, WIDTH, -90));
    }

    @Test
    public void decodeArgbDecodesAllRightAngleOrientations() throws Exception {
        int[] upright = qrRgb(PAYLOAD, WIDTH, HEIGHT, 300);
        assertEquals(PAYLOAD, QrDecoder.decodeArgb(upright, WIDTH, HEIGHT));
        for (int rotation : new int[] {90, 180, 270}) {
            int[] rotated = QrDecoder.rotateArgb(upright, WIDTH, HEIGHT, rotation);
            boolean quarterTurn = rotation == 90 || rotation == 270;
            int rotatedWidth = quarterTurn ? HEIGHT : WIDTH;
            int rotatedHeight = quarterTurn ? WIDTH : HEIGHT;
            assertEquals("argb rotation " + rotation,
                    PAYLOAD, QrDecoder.decodeArgb(rotated, rotatedWidth, rotatedHeight));
        }
    }

    @Test
    public void decodeArgbHandlesInvertedQrCode() throws Exception {
        int[] normal = qrRgb(PAYLOAD, WIDTH, HEIGHT, 300);
        int[] inverted = new int[normal.length];
        for (int i = 0; i < normal.length; i++) {
            inverted[i] = normal[i] ^ 0x00FFFFFF;
        }
        assertEquals(PAYLOAD, QrDecoder.decodeArgb(inverted, WIDTH, HEIGHT));
    }

    @Test
    public void decodeArgbDecodesUtf8Content() throws Exception {
        String text = "中文二维码 AgentTaramac";
        int[] rgb = qrRgb(text, WIDTH, HEIGHT, 300);
        assertEquals(text, QrDecoder.decodeArgb(rgb, WIDTH, HEIGHT));
    }

    @Test
    public void decodeIgnoresNonQrImages() throws Exception {
        int[] white = new int[WIDTH * HEIGHT];
        Arrays.fill(white, 0xFFFFFFFF);
        assertNull(QrDecoder.decodeArgb(white, WIDTH, HEIGHT));
        assertNull(QrDecoder.decodeYuv(luminance(white), WIDTH, HEIGHT, 0));

        int[] black = new int[WIDTH * HEIGHT];
        Arrays.fill(black, 0xFF000000);
        assertNull(QrDecoder.decodeArgb(black, WIDTH, HEIGHT));
    }

    @Test
    public void decodeRejectsLinearBarcodes() throws Exception {
        BitMatrix bars = new Code128Writer().encode("HELLO-123", BarcodeFormat.CODE_128, 320, 100);
        int canvasWidth = 360;
        int canvasHeight = 150;
        int[] pixels = new int[canvasWidth * canvasHeight];
        Arrays.fill(pixels, 0xFFFFFFFF);
        int offsetX = (canvasWidth - bars.getWidth()) / 2;
        int offsetY = (canvasHeight - bars.getHeight()) / 2;
        for (int y = 0; y < bars.getHeight(); y++) {
            for (int x = 0; x < bars.getWidth(); x++) {
                if (bars.get(x, y)) {
                    pixels[(offsetY + y) * canvasWidth + offsetX + x] = 0xFF000000;
                }
            }
        }
        assertNull(QrDecoder.decodeArgb(pixels, canvasWidth, canvasHeight));
    }

    @Test
    public void decodeRejectsMissingOrShortBuffers() {
        assertNull(QrDecoder.decodeArgb(null, WIDTH, HEIGHT));
        assertNull(QrDecoder.decodeArgb(new int[WIDTH * HEIGHT - 1], WIDTH, HEIGHT));
        assertNull(QrDecoder.decodeArgb(new int[16], WIDTH, HEIGHT));
        assertNull(QrDecoder.decodeYuv(null, WIDTH, HEIGHT, 0));
        assertNull(QrDecoder.decodeYuv(new byte[WIDTH * HEIGHT - 1], WIDTH, HEIGHT, 0));
        assertNull(QrDecoder.decodeArgb(new int[0], 0, HEIGHT));
    }

    @Test
    public void clockwiseRotationsComposeBackToOriginal() {
        int[] rgb = new int[] {1, 2, 3, 4, 5, 6};
        int[] quarter = QrDecoder.rotateArgb(rgb, 3, 2, 90);
        assertArrayEquals(new int[] {4, 1, 5, 2, 6, 3}, quarter);
        assertArrayEquals(rgb, QrDecoder.rotateArgb(quarter, 2, 3, 270));

        byte[] luma = new byte[] {1, 2, 3, 4, 5, 6};
        byte[] rotatedLuma = QrDecoder.rotateLuminance(luma, 3, 2, 90);
        assertArrayEquals(new byte[] {4, 1, 5, 2, 6, 3}, rotatedLuma);
        assertArrayEquals(luma, QrDecoder.rotateLuminance(rotatedLuma, 2, 3, 270));
    }

    private static int[] qrRgb(String text, int canvasWidth, int canvasHeight, int qrSize)
            throws WriterException {
        Map<EncodeHintType, Object> hints = new EnumMap<>(EncodeHintType.class);
        hints.put(EncodeHintType.CHARACTER_SET, "UTF-8");
        hints.put(EncodeHintType.MARGIN, 4);
        BitMatrix matrix = new QRCodeWriter().encode(text, BarcodeFormat.QR_CODE,
                qrSize, qrSize, hints);
        int[] pixels = new int[canvasWidth * canvasHeight];
        Arrays.fill(pixels, 0xFFFFFFFF);
        int offsetX = (canvasWidth - matrix.getWidth()) / 2;
        int offsetY = (canvasHeight - matrix.getHeight()) / 2;
        for (int y = 0; y < matrix.getHeight(); y++) {
            for (int x = 0; x < matrix.getWidth(); x++) {
                if (matrix.get(x, y)) {
                    pixels[(offsetY + y) * canvasWidth + offsetX + x] = 0xFF000000;
                }
            }
        }
        return pixels;
    }

    private static byte[] luminance(int[] argb) {
        byte[] y = new byte[argb.length];
        for (int i = 0; i < argb.length; i++) {
            y[i] = (byte) ((argb[i] >> 8) & 0xFF);
        }
        return y;
    }
}
