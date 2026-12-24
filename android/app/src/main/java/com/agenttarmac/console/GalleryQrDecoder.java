package com.agenttarmac.console;

import android.content.ContentResolver;
import android.content.Context;
import android.graphics.Bitmap;
import android.graphics.BitmapFactory;
import android.net.Uri;
import android.util.Log;

import java.io.IOException;
import java.io.InputStream;

/**
 * Reads one user-picked image through the system photo picker's URI grant and extracts a QR
 * payload from it. No storage permission is needed and the bitmap is downhipped/downsampled
 * (max edge ~2560 px before the 4-way orientation retries) to keep memory bounded.
 */
final class GalleryQrDecoder {

    private static final String TAG = "AgentTarmacScan";
    private static final int MAX_DIMENSION = 2560;
    private static final int DOWNSCALE_RETRY_MIN_SIDE = 640;

    private GalleryQrDecoder() {
    }

    /**
     * @return decoded text, or null when the image cannot be opened, holds no QR code, or the
     *         selected file is not a supported image. Never throws.
     */
    static String decode(Context context, Uri uri) {
        if (context == null || uri == null) {
            return null;
        }
        try {
            BitmapFactory.Options bounds = new BitmapFactory.Options();
            bounds.inJustDecodeBounds = true;
            ContentResolver resolver = context.getContentResolver();
            try (InputStream in = resolver.openInputStream(uri)) {
                if (in == null) {
                    return null;
                }
                BitmapFactory.decodeStream(in, null, bounds);
            }
            if (bounds.outWidth <= 0 || bounds.outHeight <= 0) {
                return null;
            }
            int sample = 1;
            while (Math.max(bounds.outWidth / sample, bounds.outHeight / sample) > MAX_DIMENSION) {
                sample *= 2;
            }
            return decodeWithSample(context, uri, sample);
        } catch (Throwable t) {
            // Includes OutOfMemoryError / SecurityException / decoder failures: caller treats as
            // "no QR found" and shows the existing failure feedback.
            Log.w(TAG, "gallery image decode failed", t);
            return null;
        }
    }

    private static String decodeWithSample(Context context, Uri uri, int sample) throws IOException {
        Bitmap bitmap = null;
        try {
            BitmapFactory.Options options = new BitmapFactory.Options();
            options.inSampleSize = sample;
            options.inPreferredConfig = Bitmap.Config.ARGB_8888;
            options.inScaled = false;
            try (InputStream in = context.getContentResolver().openInputStream(uri)) {
                if (in == null) {
                    return null;
                }
                bitmap = BitmapFactory.decodeStream(in, null, options);
            }
            if (bitmap == null) {
                return null;
            }
            String text = decodeBitmap(bitmap);
            if (text != null) {
                return text;
            }
            // A slightly sharper/blurrier retry: downscaling can help dense or noisy photos.
            int width = bitmap.getWidth();
            int height = bitmap.getHeight();
            if (Math.max(width, height) >= DOWNSCALE_RETRY_MIN_SIDE) {
                Bitmap half = Bitmap.createScaledBitmap(bitmap,
                        Math.max(1, width / 2), Math.max(1, height / 2), true);
                if (half != bitmap) {
                    try {
                        return decodeBitmap(half);
                    } finally {
                        half.recycle();
                    }
                }
            }
            return null;
        } finally {
            if (bitmap != null) {
                bitmap.recycle();
            }
        }
    }

    private static String decodeBitmap(Bitmap bitmap) {
        int width = bitmap.getWidth();
        int height = bitmap.getHeight();
        if (width <= 0 || height <= 0) {
            return null;
        }
        int[] pixels = new int[width * height];
        bitmap.getPixels(pixels, 0, width, 0, 0, width, height);
        return QrDecoder.decodeArgb(pixels, width, height);
    }
}
