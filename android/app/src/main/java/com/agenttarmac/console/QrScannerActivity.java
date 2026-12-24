package com.agenttarmac.console;

import android.Manifest;
import android.content.ActivityNotFoundException;
import android.content.Context;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Matrix;
import android.graphics.SurfaceTexture;
import android.hardware.Camera;
import android.net.Uri;
import android.os.Bundle;
import android.util.Log;
import android.view.Surface;
import android.view.TextureView;
import android.view.View;
import android.view.ViewTreeObserver;
import android.widget.Button;
import android.widget.ProgressBar;
import android.widget.TextView;

import androidx.activity.result.ActivityResultLauncher;
import androidx.activity.result.PickVisualMediaRequest;
import androidx.activity.result.contract.ActivityResultContracts;
import androidx.appcompat.app.AppCompatActivity;
import androidx.core.content.ContextCompat;

import java.util.List;
import java.util.concurrent.ExecutorService;
import java.util.concurrent.Executors;

/**
 * Self-contained QR scanner page for AgentTarmac.
 *
 * <p>It replaces the stock ZXing capture activity with UI that matches the console: a live
 * full-bleed camera preview, a rounded viewfinder with amber corner brackets and sweep line,
 * the prompt, and two actions (pick from gallery / manual input). It returns a result to
 * {@link MainActivity}; all pairing, parsing, persistence and fallback dialogs stay there so the
 * camera and gallery paths converge on the exact same binding flow.</p>
 */
public class QrScannerActivity extends AppCompatActivity
        implements TextureView.SurfaceTextureListener, Camera.PreviewCallback {

    /** QR payload returned to MainActivity on {@link #RESULT_OK}. */
    public static final String EXTRA_SCAN_CONTENT =
            "com.agenttarmac.console.SCAN_CONTENT";
    /** User tapped "手动输入"; MainActivity should open its existing manual binding dialog. */
    public static final int RESULT_MANUAL_INPUT = RESULT_FIRST_USER + 1;
    /** Gallery image contained no readable QR code; MainActivity shows its existing error. */
    public static final int RESULT_DECODE_FAILED = RESULT_FIRST_USER + 2;

    private static final String TAG = "AgentTarmacScan";
    private static final long MAX_PREVIEW_PIXELS = 1280L * 720L;
    private static final String DEFAULT_STATUS = "将二维码放入框内，自动识别";

    private TextureView previewView;
    private ScanOverlayView overlay;
    private TextView statusView;
    private ProgressBar progressBar;
    private Button galleryButton;
    private Button manualButton;
    private ViewTreeObserver.OnGlobalLayoutListener layoutListener;

    private ExecutorService decodeExecutor;
    private Camera camera;
    private Camera.CameraInfo cameraInfo;
    private Camera.Size previewSize;
    private int previewDisplayOrientation;
    private int captureGeneration;

    private boolean surfaceReady;
    private boolean resumed;
    private boolean resultDelivered;
    private boolean galleryBusy;
    private boolean frameInFlight;

    private final ActivityResultLauncher<PickVisualMediaRequest> pickImageLauncher =
            registerForActivityResult(new ActivityResultContracts.PickVisualMedia(), uri -> {
                if (uri == null) {
                    // User backed out of the system picker: stay on the scanner, camera resumes.
                    return;
                }
                decodeGalleryImage(uri);
            });

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        setContentView(R.layout.activity_qr_scanner);

        previewView = findViewById(R.id.scan_preview);
        overlay = findViewById(R.id.scan_overlay);
        statusView = findViewById(R.id.scan_status);
        progressBar = findViewById(R.id.scan_progress);
        galleryButton = findViewById(R.id.scan_gallery);
        manualButton = findViewById(R.id.scan_manual);

        decodeExecutor = Executors.newSingleThreadExecutor(runnable -> {
            Thread thread = new Thread(runnable, "agenthub-qr-decode");
            thread.setDaemon(true);
            return thread;
        });

        previewView.setSurfaceTextureListener(this);
        findViewById(R.id.scan_back).setOnClickListener(v -> finish());
        galleryButton.setOnClickListener(v -> openGallery());
        manualButton.setOnClickListener(v -> finishWithResult(RESULT_MANUAL_INPUT));

        final View hole = findViewById(R.id.scan_hole);
        hole.addOnLayoutChangeListener((v, left, top, right, bottom,
                                         oldLeft, oldTop, oldRight, oldBottom) -> syncOverlayFrame());
        final View root = findViewById(R.id.scan_root);
        layoutListener = this::syncOverlayFrame;
        root.getViewTreeObserver().addOnGlobalLayoutListener(layoutListener);
        root.post(this::syncOverlayFrame);
    }

    /**
     * Keeps the overlay's rounded cutout aligned with the reserved {@code scan_hole} space, so the
     * viewfinder never sits underneath the header, prompt or action buttons in either orientation.
     */
    private void syncOverlayFrame() {
        View hole = findViewById(R.id.scan_hole);
        if (overlay == null || hole == null || hole.getWidth() <= 0 || hole.getHeight() <= 0) {
            return;
        }
        int[] holeLocation = new int[2];
        int[] overlayLocation = new int[2];
        hole.getLocationInWindow(holeLocation);
        overlay.getLocationInWindow(overlayLocation);
        float left = holeLocation[0] - overlayLocation[0];
        float top = holeLocation[1] - overlayLocation[1];
        overlay.setFrameRect(left, top, left + hole.getWidth(), top + hole.getHeight());
    }

    @Override
    protected void onResume() {
        super.onResume();
        resumed = true;
        startCameraIfReady();
    }

    @Override
    protected void onPause() {
        resumed = false;
        releaseCamera();
        super.onPause();
    }

    @Override
    protected void onDestroy() {
        releaseCamera();
        if (decodeExecutor != null) {
            decodeExecutor.shutdownNow();
        }
        View root = findViewById(R.id.scan_root);
        if (root != null && layoutListener != null
                && root.getViewTreeObserver().isAlive()) {
            root.getViewTreeObserver().removeOnGlobalLayoutListener(layoutListener);
        }
        super.onDestroy();
    }

    // ---------------------------------------------------------------------------------------
    // Camera preview
    // ---------------------------------------------------------------------------------------

    @Override
    public void onSurfaceTextureAvailable(SurfaceTexture surface, int width, int height) {
        surfaceReady = true;
        startCameraIfReady();
    }

    @Override
    public void onSurfaceTextureSizeChanged(SurfaceTexture surface, int width, int height) {
        updatePreviewTransform();
        syncOverlayFrame();
    }

    @Override
    public boolean onSurfaceTextureDestroyed(SurfaceTexture surface) {
        surfaceReady = false;
        releaseCamera();
        return true;
    }

    @Override
    public void onSurfaceTextureUpdated(SurfaceTexture surface) {
        // Frames are delivered through Camera.PreviewCallback.
    }

    private void startCameraIfReady() {
        if (!resumed || resultDelivered || galleryBusy || !surfaceReady || camera != null) {
            return;
        }
        if (ContextCompat.checkSelfPermission(this, Manifest.permission.CAMERA)
                != PackageManager.PERMISSION_GRANTED) {
            setStatus("需要相机权限才能扫码；可从相册选择或手动输入", R.color.scan_amber);
            return;
        }
        if (previewView == null || previewView.getSurfaceTexture() == null) {
            return;
        }

        Camera opened = null;
        try {
            int cameraId = findBackCameraId();
            if (cameraId < 0) {
                setStatus("未找到可用相机；可从相册选择二维码或手动输入", R.color.scan_amber);
                return;
            }
            Camera.CameraInfo info = new Camera.CameraInfo();
            Camera.getCameraInfo(cameraId, info);
            int displayOrientation = computeDisplayOrientation(info);

            opened = Camera.open(cameraId);
            if (opened == null) {
                setStatus("相机不可用，可从相册选择二维码或手动输入", R.color.scan_amber);
                return;
            }
            opened.setDisplayOrientation(displayOrientation);

            Camera.Parameters parameters = opened.getParameters();
            Camera.Size chosen = choosePreviewSize(
                    parameters == null ? null : parameters.getSupportedPreviewSizes());
            if (chosen == null) {
                opened.release();
                opened = null;
                setStatus("相机不可用，可从相册选择二维码或手动输入", R.color.scan_amber);
                return;
            }
            Camera.Size applied = applyParameters(opened, chosen);
            if (applied != null) {
                chosen = applied;
            }

            opened.setPreviewTexture(previewView.getSurfaceTexture());
            opened.setPreviewCallbackWithBuffer(this);
            int frameBytes = chosen.width * chosen.height * 3 / 2;
            opened.addCallbackBuffer(new byte[frameBytes]);
            opened.addCallbackBuffer(new byte[frameBytes]);

            camera = opened;
            cameraInfo = info;
            previewSize = chosen;
            previewDisplayOrientation = displayOrientation;
            frameInFlight = false;

            opened.startPreview();
            updatePreviewTransform();
            setStatus(DEFAULT_STATUS, R.color.scan_muted);
            Log.i(TAG, "camera preview started " + chosen.width + "x" + chosen.height
                    + " rotation=" + displayOrientation);
        } catch (Exception e) {
            Log.w(TAG, "camera start failed", e);
            if (opened != null) {
                try {
                    opened.release();
                } catch (RuntimeException ignored) {
                    // Already released / camera service gone.
                }
            }
            camera = null;
            cameraInfo = null;
            previewSize = null;
            setStatus("相机不可用，可从相册选择二维码或手动输入", R.color.scan_amber);
        }
    }

    private static int findBackCameraId() {
        int count = Camera.getNumberOfCameras();
        Camera.CameraInfo info = new Camera.CameraInfo();
        for (int i = 0; i < count; i++) {
            Camera.getCameraInfo(i, info);
            if (info.facing == Camera.CameraInfo.CAMERA_FACING_BACK) {
                return i;
            }
        }
        return count > 0 ? 0 : -1;
    }

    private int computeDisplayOrientation(Camera.CameraInfo info) {
        int rotation = getWindowManager().getDefaultDisplay().getRotation();
        int degrees;
        if (rotation == Surface.ROTATION_90) {
            degrees = 90;
        } else if (rotation == Surface.ROTATION_180) {
            degrees = 180;
        } else if (rotation == Surface.ROTATION_270) {
            degrees = 270;
        } else {
            degrees = 0;
        }
        if (info.facing == Camera.CameraInfo.CAMERA_FACING_FRONT) {
            int result = (info.orientation + degrees) % 360;
            return (360 - result) % 360;
        }
        return (info.orientation - degrees + 360) % 360;
    }

    /**
     * Prefers the largest preview under 720p (enough for dense QR codes, cheap to decode per
     * frame), falling back to the smallest available size on unusual cameras.
     */
    private static Camera.Size choosePreviewSize(List<Camera.Size> sizes) {
        if (sizes == null || sizes.isEmpty()) {
            return null;
        }
        Camera.Size bestUnder = null;
        long bestUnderPixels = -1L;
        Camera.Size smallest = null;
        long smallestPixels = Long.MAX_VALUE;
        for (Camera.Size size : sizes) {
            if (size == null || size.width <= 0 || size.height <= 0) {
                continue;
            }
            long pixels = (long) size.width * size.height;
            if (pixels <= MAX_PREVIEW_PIXELS
                    && (pixels > bestUnderPixels
                    || (pixels == bestUnderPixels && bestUnder != null
                    && size.width > bestUnder.width))) {
                bestUnder = size;
                bestUnderPixels = pixels;
            }
            if (pixels < smallestPixels
                    || (pixels == smallestPixels && smallest != null
                    && size.width > smallest.width)) {
                smallest = size;
                smallestPixels = pixels;
            }
        }
        return bestUnder != null ? bestUnder : smallest;
    }

    /**
     * Applies the preview size plus a continuous/auto focus mode when the device supports it.
     * Some cameras reject the focus mode combined with a size, so retry with size only.
     */
    private static Camera.Size applyParameters(Camera camera, Camera.Size size) {
        Camera.Parameters target = camera.getParameters();
        target.setPreviewSize(size.width, size.height);
        List<String> focusModes = target.getSupportedFocusModes();
        String focus = null;
        if (focusModes != null) {
            String[] preferred = {
                    Camera.Parameters.FOCUS_MODE_CONTINUOUS_PICTURE,
                    Camera.Parameters.FOCUS_MODE_CONTINUOUS_VIDEO,
                    Camera.Parameters.FOCUS_MODE_AUTO
            };
            for (String mode : preferred) {
                if (focusModes.contains(mode)) {
                    focus = mode;
                    break;
                }
            }
        }
        if (focus != null) {
            target.setFocusMode(focus);
        }
        try {
            camera.setParameters(target);
        } catch (RuntimeException e) {
            Log.w(TAG, "camera rejected parameters, retrying with preview size only", e);
            Camera.Parameters fallback = camera.getParameters();
            fallback.setPreviewSize(size.width, size.height);
            camera.setParameters(fallback);
        }
        Camera.Parameters now = camera.getParameters();
        return now == null ? null : now.getPreviewSize();
    }

    /**
     * TextureView shows the whole sensor buffer; scale around the centre to cover the view
     * without stretching or bars, then mirror front-camera previews.
     */
    private void updatePreviewTransform() {
        if (previewView == null || previewSize == null) {
            return;
        }
        int viewWidth = previewView.getWidth();
        int viewHeight = previewView.getHeight();
        if (viewWidth <= 0 || viewHeight <= 0) {
            return;
        }
        boolean quarterTurn = previewDisplayOrientation == 90
                || previewDisplayOrientation == 270;
        float bufferWidth = quarterTurn ? previewSize.height : previewSize.width;
        float bufferHeight = quarterTurn ? previewSize.width : previewSize.height;
        float scale = Math.max(viewWidth / bufferWidth, viewHeight / bufferHeight);
        Matrix matrix = new Matrix();
        matrix.setScale(scale, scale, viewWidth / 2f, viewHeight / 2f);
        if (cameraInfo != null
                && cameraInfo.facing == Camera.CameraInfo.CAMERA_FACING_FRONT) {
            matrix.postScale(-1f, 1f, viewWidth / 2f, viewHeight / 2f);
        }
        previewView.setTransform(matrix);
    }

    @Override
    public void onPreviewFrame(byte[] data, Camera source) {
        if (data == null) {
            return;
        }
        if (source == null || camera == null || source != camera) {
            return;
        }
        Camera.Size size = previewSize;
        if (size == null || data.length < size.width * size.height) {
            recycleBuffer(source, data);
            return;
        }
        if (resumed && !resultDelivered && !galleryBusy && !frameInFlight && decodeExecutor != null) {
            frameInFlight = true;
            final int width = size.width;
            final int height = size.height;
            final int rotation = previewDisplayOrientation;
            final int generation = captureGeneration;
            final int luminanceLength = width * height;
            final byte[] luminance = new byte[luminanceLength];
            System.arraycopy(data, 0, luminance, 0, luminanceLength);
            try {
                decodeExecutor.execute(() -> {
                    String text = null;
                    try {
                        text = QrDecoder.decodeYuv(luminance, width, height, rotation);
                    } catch (Throwable t) {
                        Log.w(TAG, "camera frame decode error", t);
                    }
                    final String found = text;
                    runOnUiThread(() -> {
                        if (generation != captureGeneration) {
                            return; // Stale frame from a paused / released camera session.
                        }
                        frameInFlight = false;
                        if (found != null && resumed && !galleryBusy && !resultDelivered
                                && !isFinishing() && !isDestroyed()) {
                            deliverScan(found);
                        }
                    });
                });
            } catch (RuntimeException e) {
                frameInFlight = false;
                Log.w(TAG, "camera frame not scheduled", e);
            }
        }
        recycleBuffer(source, data);
    }

    private static void recycleBuffer(Camera source, byte[] data) {
        try {
            source.addCallbackBuffer(data);
        } catch (RuntimeException ignored) {
            // Camera released while the buffer was being handed back.
        }
    }

    private void releaseCamera() {
        captureGeneration++;
        frameInFlight = false;
        Camera current = camera;
        camera = null;
        cameraInfo = null;
        previewSize = null;
        if (current != null) {
            try {
                current.setPreviewCallbackWithBuffer(null);
            } catch (RuntimeException ignored) {
                // Camera service already gone.
            }
            try {
                current.stopPreview();
            } catch (RuntimeException ignored) {
                // Preview was not started or already stopped.
            }
            try {
                current.release();
            } catch (RuntimeException ignored) {
                // Already released.
            }
        }
    }

    // ---------------------------------------------------------------------------------------
    // Gallery path
    // ---------------------------------------------------------------------------------------

    private void openGallery() {
        if (galleryBusy || resultDelivered) {
            return;
        }
        PickVisualMediaRequest request = new PickVisualMediaRequest.Builder()
                .setMediaType(ActivityResultContracts.PickVisualMedia.ImageOnly.INSTANCE)
                .build();
        try {
            pickImageLauncher.launch(request);
        } catch (ActivityNotFoundException e) {
            Log.w(TAG, "no system image picker available", e);
            setStatus("无法打开系统图片选择器，请改用手动输入", R.color.scan_amber);
        }
    }

    private void decodeGalleryImage(Uri uri) {
        if (uri == null || resultDelivered) {
            return;
        }
        galleryBusy = true;
        releaseCamera();
        setBusyUi(true);
        final Context appContext = getApplicationContext();
        try {
            decodeExecutor.execute(() -> {
                String text = null;
                try {
                    text = GalleryQrDecoder.decode(appContext, uri);
                } catch (Throwable t) {
                    Log.w(TAG, "gallery decode failed", t);
                }
                final String found = text;
                runOnUiThread(() -> {
                    galleryBusy = false;
                    if (isFinishing() || isDestroyed() || resultDelivered) {
                        return;
                    }
                    setBusyUi(false);
                    if (found != null) {
                        deliverScan(found);
                    } else {
                        deliverFailure();
                    }
                });
            });
        } catch (RuntimeException e) {
            galleryBusy = false;
            setBusyUi(false);
            Log.w(TAG, "gallery decode not scheduled", e);
            deliverFailure();
        }
    }

    private void setBusyUi(boolean busy) {
        galleryButton.setEnabled(!busy);
        progressBar.setVisibility(busy ? View.VISIBLE : View.GONE);
        if (busy) {
            setStatus("正在识别图片…", R.color.scan_ink);
        } else {
            setStatus(DEFAULT_STATUS, R.color.scan_muted);
        }
    }

    private void setStatus(String message, int colorRes) {
        if (statusView == null) {
            return;
        }
        statusView.setText(message);
        statusView.setTextColor(ContextCompat.getColor(this, colorRes));
    }

    // ---------------------------------------------------------------------------------------
    // Result delivery
    // ---------------------------------------------------------------------------------------

    private void deliverScan(String text) {
        if (resultDelivered) {
            return;
        }
        resultDelivered = true;
        releaseCamera();
        setResult(RESULT_OK, new Intent().putExtra(EXTRA_SCAN_CONTENT, text));
        finish();
    }

    private void deliverFailure() {
        if (resultDelivered) {
            return;
        }
        resultDelivered = true;
        releaseCamera();
        setResult(RESULT_DECODE_FAILED);
        finish();
    }

    private void finishWithResult(int resultCode) {
        if (resultDelivered) {
            return;
        }
        resultDelivered = true;
        releaseCamera();
        setResult(resultCode);
        finish();
    }
}
