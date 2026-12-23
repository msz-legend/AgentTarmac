package com.agenttarmac.console;

import android.content.Context;
import android.graphics.Canvas;
import android.graphics.Color;
import android.graphics.LinearGradient;
import android.graphics.Paint;
import android.graphics.Path;
import android.graphics.RectF;
import android.graphics.Shader;
import android.os.SystemClock;
import android.util.AttributeSet;
import android.view.View;

import androidx.core.content.ContextCompat;

/**
 * Viewfinder chrome drawn over the camera preview.
 *
 * <p>The view itself never intercepts touches and contains no camera logic. The activity keeps
 * the {@code scan_hole} layout bounds in sync via {@link #setFrameRect(float, float, float,
 * float)} so the rounded cutout always matches the reserved space between the header and the
 * guidance / action panel in both portrait and landscape.</p>
 */
public final class ScanOverlayView extends View {

    private static final long SWEEP_PERIOD_MS = 2400L;
    private static final float DEFAULT_CORNER_RADIUS_DP = 22f;
    private static final float DEFAULT_CORNER_LENGTH_DP = 24f;
    private static final float SCAN_INSET_DP = 12f;
    private static final float CORNER_STROKE_DP = 3f;
    private static final float SCAN_LINE_STROKE_DP = 1.8f;
    private static final float SCAN_GLOW_STROKE_DP = 8f;

    private final Paint scrimPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint borderPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint cornerPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint scanLinePaint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Paint scanGlowPaint = new Paint(Paint.ANTI_ALIAS_FLAG);
    private final Path scrimPath = new Path();
    private final Path cornerPath = new Path();
    private final RectF frame = new RectF();
    private final RectF arcRect = new RectF();

    private final float cornerRadius;
    private final float cornerLength;
    private final float scanInset;
    private final int amberColor;
    private final int transparentAmber;
    private final int borderColor;

    private boolean hasFrame;
    private float scanLeft;
    private float scanRight;
    private float scanTop;
    private float scanBottom;
    private long sweepStartedAt;

    public ScanOverlayView(Context context, AttributeSet attrs) {
        super(context, attrs);
        float density = getResources().getDisplayMetrics().density;
        cornerRadius = DEFAULT_CORNER_RADIUS_DP * density;
        cornerLength = DEFAULT_CORNER_LENGTH_DP * density;
        scanInset = SCAN_INSET_DP * density;
        amberColor = ContextCompat.getColor(context, R.color.scan_amber);
        transparentAmber = Color.argb(0, Color.red(amberColor), Color.green(amberColor),
                Color.blue(amberColor));
        borderColor = ContextCompat.getColor(context, R.color.scan_line);

        scrimPaint.setStyle(Paint.Style.FILL);
        // Same warm charcoal as the console background, mostly opaque outside the cutout.
        scrimPaint.setColor(Color.argb(0xCC, 0x1C, 0x17, 0x14));

        borderPaint.setStyle(Paint.Style.STROKE);
        borderPaint.setStrokeWidth(1f * density);
        borderPaint.setColor(borderColor);

        cornerPaint.setStyle(Paint.Style.STROKE);
        cornerPaint.setStrokeWidth(CORNER_STROKE_DP * density);
        cornerPaint.setStrokeCap(Paint.Cap.ROUND);
        cornerPaint.setStrokeJoin(Paint.Join.ROUND);
        cornerPaint.setColor(amberColor);

        scanLinePaint.setStyle(Paint.Style.STROKE);
        scanLinePaint.setStrokeWidth(SCAN_LINE_STROKE_DP * density);
        scanLinePaint.setStrokeCap(Paint.Cap.ROUND);

        scanGlowPaint.setStyle(Paint.Style.STROKE);
        scanGlowPaint.setStrokeWidth(SCAN_GLOW_STROKE_DP * density);
        scanGlowPaint.setStrokeCap(Paint.Cap.ROUND);
        scanGlowPaint.setAlpha(0x50);

        sweepStartedAt = SystemClock.uptimeMillis();
        setWillNotDraw(false);
    }

    /**
     * Sets the viewfinder window in this view's coordinates. Ignored while bounds are not finite
     * or empty.
     */
    public void setFrameRect(float left, float top, float right, float bottom) {
        if (!isFinite(left) || !isFinite(top) || !isFinite(right) || !isFinite(bottom)) {
            return;
        }
        if (right <= left || bottom <= top) {
            return;
        }
        if (hasFrame && frame.left == left && frame.top == top && frame.right == right
                && frame.bottom == bottom) {
            return;
        }
        frame.set(left, top, right, bottom);
        hasFrame = true;
        rebuildLayers();
        invalidate();
    }

    /** Test/diagnostic accessor for the current viewfinder bounds. */
    boolean hasFrame() {
        return hasFrame;
    }

    @Override
    protected void onSizeChanged(int w, int h, int oldw, int oldh) {
        super.onSizeChanged(w, h, oldw, oldh);
        if (hasFrame) {
            rebuildLayers();
        }
    }

    private void rebuildLayers() {
        int width = getWidth();
        int height = getHeight();
        if (width <= 0 || height <= 0) {
            return;
        }
        scrimPath.reset();
        scrimPath.setFillType(Path.FillType.EVEN_ODD);
        scrimPath.addRect(0f, 0f, width, height, Path.Direction.CW);
        scrimPath.addRoundRect(frame, cornerRadius, cornerRadius, Path.Direction.CW);

        float centerX = frame.centerX();
        scanLeft = Math.min(frame.left + scanInset, centerX);
        scanRight = Math.max(frame.right - scanInset, centerX + 1f);
        scanTop = Math.min(frame.top + scanInset, frame.centerY());
        scanBottom = Math.max(frame.bottom - scanInset, frame.centerY() + 1f);

        Shader shader = new LinearGradient(scanLeft, 0f, scanRight, 0f,
                new int[] {transparentAmber, amberColor, transparentAmber},
                new float[] {0f, 0.5f, 1f}, Shader.TileMode.CLAMP);
        scanLinePaint.setShader(shader);
        scanGlowPaint.setShader(shader);
    }

    @Override
    protected void onDraw(Canvas canvas) {
        super.onDraw(canvas);
        if (!hasFrame || getWidth() <= 0 || getHeight() <= 0) {
            return;
        }
        canvas.drawPath(scrimPath, scrimPaint);

        float width = frame.width();
        float height = frame.height();
        float radius = Math.min(cornerRadius, Math.min(width, height) / 2f);

        // Hairline outline of the rounded cutout.
        canvas.drawRoundRect(frame, radius, radius, borderPaint);
        drawCornerBrackets(canvas, radius);

        // A gently glowing amber line sweeps down and back up inside the cutout.
        float span = Math.max(1f, scanBottom - scanTop);
        long elapsed = SystemClock.uptimeMillis() - sweepStartedAt;
        float phase = (elapsed % SWEEP_PERIOD_MS) / (float) SWEEP_PERIOD_MS;
        float triangle = phase < 0.5f ? phase * 2f : (1f - phase) * 2f;
        float y = scanTop + span * triangle;
        canvas.drawLine(scanLeft, y, scanRight, y, scanGlowPaint);
        canvas.drawLine(scanLeft, y, scanRight, y, scanLinePaint);

        postInvalidateOnAnimation();
    }

    private void drawCornerBrackets(Canvas canvas, float radius) {
        float half = Math.min(frame.width(), frame.height()) / 2f;
        float length = Math.min(cornerLength, half - radius);
        if (length < 2f) {
            return;
        }
        float left = frame.left;
        float top = frame.top;
        float right = frame.right;
        float bottom = frame.bottom;
        cornerPath.reset();

        // Top-left: left edge up, rounded corner, top edge right.
        cornerPath.moveTo(left, top + radius + length);
        cornerPath.lineTo(left, top + radius);
        arcRect.set(left, top, left + 2f * radius, top + 2f * radius);
        cornerPath.arcTo(arcRect, 180f, 90f, false);
        cornerPath.lineTo(left + radius + length, top);

        // Top-right: top edge right, rounded corner, right edge down.
        cornerPath.moveTo(right - radius - length, top);
        cornerPath.lineTo(right - radius, top);
        arcRect.set(right - 2f * radius, top, right, top + 2f * radius);
        cornerPath.arcTo(arcRect, 270f, 90f, false);
        cornerPath.lineTo(right, top + radius + length);

        // Bottom-right: right edge down, rounded corner, bottom edge left.
        cornerPath.moveTo(right, bottom - radius - length);
        cornerPath.lineTo(right, bottom - radius);
        arcRect.set(right - 2f * radius, bottom - 2f * radius, right, bottom);
        cornerPath.arcTo(arcRect, 0f, 90f, false);
        cornerPath.lineTo(right - radius - length, bottom);

        // Bottom-left: bottom edge left, rounded corner, left edge up.
        cornerPath.moveTo(left + radius + length, bottom);
        cornerPath.lineTo(left + radius, bottom);
        arcRect.set(left, bottom - 2f * radius, left + 2f * radius, bottom);
        cornerPath.arcTo(arcRect, 90f, 90f, false);
        cornerPath.lineTo(left, bottom - radius - length);

        canvas.drawPath(cornerPath, cornerPaint);
    }

    @Override
    protected void onWindowVisibilityChanged(int visibility) {
        super.onWindowVisibilityChanged(visibility);
        if (visibility == VISIBLE) {
            sweepStartedAt = SystemClock.uptimeMillis();
            postInvalidateOnAnimation();
        }
    }

    private static boolean isFinite(float value) {
        return !Float.isNaN(value) && !Float.isInfinite(value);
    }
}
