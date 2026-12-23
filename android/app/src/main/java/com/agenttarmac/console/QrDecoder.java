package com.agenttarmac.console;

import com.google.zxing.BarcodeFormat;
import com.google.zxing.BinaryBitmap;
import com.google.zxing.DecodeHintType;
import com.google.zxing.LuminanceSource;
import com.google.zxing.MultiFormatReader;
import com.google.zxing.PlanarYUVLuminanceSource;
import com.google.zxing.RGBLuminanceSource;
import com.google.zxing.ReaderException;
import com.google.zxing.common.GlobalHistogramBinarizer;
import com.google.zxing.common.HybridBinarizer;

import java.util.Collections;
import java.util.EnumMap;
import java.util.Map;

/**
 * Pure-Java QR decoding shared by the live camera path (Y plane) and the gallery path (ARGB).
 * No Android classes are referenced here, so the same code is covered by plain JUnit tests.
 *
 * <p>Only QR codes are accepted. Decoding always normalises sensor / photo orientation to upright
 * first and then tries hybrid and global binarizers on both normal and inverted luminance.</p>
 */
final class QrDecoder {

    private static final Map<DecodeHintType, Object> QR_ONLY_HINTS;

    static {
        EnumMap<DecodeHintType, Object> hints = new EnumMap<>(DecodeHintType.class);
        hints.put(DecodeHintType.POSSIBLE_FORMATS, Collections.singletonList(BarcodeFormat.QR_CODE));
        hints.put(DecodeHintType.TRY_HARDER, Boolean.TRUE);
        hints.put(DecodeHintType.CHARACTER_SET, "UTF-8");
        QR_ONLY_HINTS = Collections.unmodifiableMap(hints);
    }

    private QrDecoder() {
    }

    /**
     * Decodes the Y plane of a camera preview frame.
     *
     * @param rotationDegrees clockwise rotation to apply to the sensor image so it is upright
     * @return decoded text, or null when no QR code can be read
     */
    static String decodeYuv(byte[] yPlane, int width, int height, int rotationDegrees) {
        if (yPlane == null || width <= 0 || height <= 0) {
            return null;
        }
        long area = (long) width * height;
        if (area > Integer.MAX_VALUE || yPlane.length < (int) area) {
            return null;
        }
        int rotation = normalizeRotation(rotationDegrees);
        boolean quarterTurn = rotation == 90 || rotation == 270;
        byte[] upright = rotateLuminance(yPlane, width, height, rotation);
        int outWidth = quarterTurn ? height : width;
        int outHeight = quarterTurn ? width : height;
        PlanarYUVLuminanceSource source = new PlanarYUVLuminanceSource(
                upright, outWidth, outHeight, 0, 0, outWidth, outHeight, false);
        return decodeSource(source);
    }

    /**
     * Decodes a QR code from ARGB pixels, trying all four right-angle orientations.
     *
     * @return decoded text, or null when no QR code can be read
     */
    static String decodeArgb(int[] pixels, int width, int height) {
        if (pixels == null || width <= 0 || height <= 0) {
            return null;
        }
        long area = (long) width * height;
        if (area > Integer.MAX_VALUE || pixels.length < (int) area) {
            return null;
        }
        String direct = decodeSource(new RGBLuminanceSource(width, height, pixels));
        if (direct != null) {
            return direct;
        }
        int[] rotations = {90, 180, 270};
        for (int rotation : rotations) {
            boolean quarterTurn = rotation == 90 || rotation == 270;
            int[] upright = rotateArgb(pixels, width, height, rotation);
            int outWidth = quarterTurn ? height : width;
            int outHeight = quarterTurn ? width : height;
            String text = decodeSource(new RGBLuminanceSource(outWidth, outHeight, upright));
            if (text != null) {
                return text;
            }
        }
        return null;
    }

    private static String decodeSource(LuminanceSource source) {
        String text = decodeBinary(new BinaryBitmap(new HybridBinarizer(source)));
        if (text != null) {
            return text;
        }
        text = decodeBinary(new BinaryBitmap(new GlobalHistogramBinarizer(source)));
        if (text != null) {
            return text;
        }
        // ZXing 3.4.1 has no ALSO_INVERTED hint: build the inverted luminance source explicitly.
        LuminanceSource inverted = source.invert();
        text = decodeBinary(new BinaryBitmap(new HybridBinarizer(inverted)));
        if (text != null) {
            return text;
        }
        return decodeBinary(new BinaryBitmap(new GlobalHistogramBinarizer(inverted)));
    }

    private static String decodeBinary(BinaryBitmap bitmap) {
        MultiFormatReader reader = new MultiFormatReader();
        try {
            com.google.zxing.Result result = reader.decode(bitmap, QR_ONLY_HINTS);
            return result == null ? null : result.getText();
        } catch (ReaderException e) {
            return null;
        } finally {
            reader.reset();
        }
    }

    static int normalizeRotation(int degrees) {
        return ((degrees % 360) + 360) % 360;
    }

    /** Clockwise right-angle rotation of a single luminance plane. */
    static byte[] rotateLuminance(byte[] source, int width, int height, int degrees) {
        int rotation = normalizeRotation(degrees);
        if (rotation == 0) {
            return source;
        }
        byte[] out = new byte[width * height];
        if (rotation == 90) {
            for (int y = 0; y < height; y++) {
                int row = y * width;
                for (int x = 0; x < width; x++) {
                    out[x * height + (height - 1 - y)] = source[row + x];
                }
            }
        } else if (rotation == 180) {
            for (int y = 0; y < height; y++) {
                int row = y * width;
                int targetRow = (height - 1 - y) * width;
                for (int x = 0; x < width; x++) {
                    out[targetRow + (width - 1 - x)] = source[row + x];
                }
            }
        } else if (rotation == 270) {
            for (int y = 0; y < height; y++) {
                int row = y * width;
                for (int x = 0; x < width; x++) {
                    out[(width - 1 - x) * height + y] = source[row + x];
                }
            }
        } else {
            return source;
        }
        return out;
    }

    /** Clockwise right-angle rotation of ARGB pixels. */
    static int[] rotateArgb(int[] source, int width, int height, int degrees) {
        int rotation = normalizeRotation(degrees);
        if (rotation == 0) {
            return source;
        }
        int[] out = new int[width * height];
        if (rotation == 90) {
            for (int y = 0; y < height; y++) {
                int row = y * width;
                for (int x = 0; x < width; x++) {
                    out[x * height + (height - 1 - y)] = source[row + x];
                }
            }
        } else if (rotation == 180) {
            for (int y = 0; y < height; y++) {
                int row = y * width;
                int targetRow = (height - 1 - y) * width;
                for (int x = 0; x < width; x++) {
                    out[targetRow + (width - 1 - x)] = source[row + x];
                }
            }
        } else if (rotation == 270) {
            for (int y = 0; y < height; y++) {
                int row = y * width;
                for (int x = 0; x < width; x++) {
                    out[(width - 1 - x) * height + y] = source[row + x];
                }
            }
        } else {
            return source;
        }
        return out;
    }
}
