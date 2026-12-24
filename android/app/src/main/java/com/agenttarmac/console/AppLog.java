package com.agenttarmac.console;

import android.os.Build;
import android.util.Log;

import java.text.SimpleDateFormat;
import java.util.ArrayDeque;
import java.util.Date;
import java.util.Locale;

/**
 * #12: in-app ring log so a user (or a tester on a real device) can export what
 * happened without adb/logcat. Kept in memory only; exported as plain text.
 */
final class AppLog {

    private static final int MAX_LINES = 800;
    private static final ArrayDeque<String> LINES = new ArrayDeque<>();
    private static final SimpleDateFormat TS =
            new SimpleDateFormat("MM-dd HH:mm:ss.SSS", Locale.US);

    private AppLog() {
    }

    static synchronized void record(String tag, String message) {
        Log.i(tag, message);
        if (LINES.size() >= MAX_LINES) LINES.removeFirst();
        LINES.addLast(TS.format(new Date()) + " " + tag + ": " + message);
    }

    static synchronized void record(Throwable error, String message) {
        Log.e("AgentTarmac", message, error);
        if (LINES.size() >= MAX_LINES) LINES.removeFirst();
        LINES.addLast(TS.format(new Date()) + " AgentTarmac: " + message + " :: " + error);
    }

    /** Full export text: header with build/device facts, then the ring. */
    static synchronized String export() {
        StringBuilder sb = new StringBuilder();
        sb.append("AgentTarmac phone log\n");
        sb.append("app=").append(BuildConfig.VERSION_NAME)
                .append(" (").append(BuildConfig.VERSION_CODE).append(")\n");
        sb.append("device=").append(Build.MANUFACTURER).append(' ').append(Build.MODEL)
                .append(" api=").append(Build.VERSION.SDK_INT).append('\n');
        sb.append("exported=").append(new SimpleDateFormat("yyyy-MM-dd HH:mm:ss", Locale.US)
                .format(new Date())).append("\n\n");
        for (String line : LINES) sb.append(line).append('\n');
        return sb.toString();
    }

    static synchronized int size() {
        return LINES.size();
    }
}
