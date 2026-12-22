package com.agenttarmac.console;

import android.app.NotificationChannel;
import android.app.NotificationManager;
import android.app.PendingIntent;
import android.content.Context;
import android.content.Intent;
import android.os.Build;

import androidx.core.app.NotificationCompat;

import org.json.JSONObject;

/**
 * Posts the heads-up "待放行" notification when a new permission request
 * reaches the phone over the console WS. The Web side calls in through the
 * AgentHubBridge contract; tapping the notification opens the clearance desk.
 */
final class ApprovalNotifier {

    static final String EXTRA_OPEN_DESK = "open_desk";
    private static final String CHANNEL_ID = "approvals";

    private final Context context;

    ApprovalNotifier(Context context) {
        this.context = context.getApplicationContext();
    }

    static void ensureChannel(Context context) {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return;
        NotificationManager nm = (NotificationManager)
                context.getSystemService(Context.NOTIFICATION_SERVICE);
        if (nm == null || nm.getNotificationChannel(CHANNEL_ID) != null) return;
        NotificationChannel ch = new NotificationChannel(CHANNEL_ID,
                "待放行请求", NotificationManager.IMPORTANCE_HIGH);
        ch.setDescription("Agent 请求权限审批时弹出提醒");
        ch.enableVibration(true);
        nm.createNotificationChannel(ch);
    }

    /** payload JSON: {requestId, tool, risk, command, reason} */
    void post(String json) {
        String requestId = "";
        String tool = "";
        String risk = "";
        String detail = "";
        try {
            JSONObject o = new JSONObject(json == null ? "" : json);
            requestId = o.optString("requestId", "");
            tool = o.optString("tool", "");
            risk = o.optString("risk", "");
            detail = o.optString("command", "");
            if (detail.isEmpty()) detail = o.optString("reason", "");
        } catch (Exception ignored) {
            // Malformed payload still deserves a generic popup.
        }
        ensureChannel(context);

        Intent open = new Intent(context, MainActivity.class);
        open.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        open.putExtra(EXTRA_OPEN_DESK, true);
        PendingIntent pi = PendingIntent.getActivity(context,
                (requestId.hashCode()), open,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);

        String title = "待放行" + (tool.isEmpty() ? "" : " · " + tool);
        NotificationCompat.Builder b = new NotificationCompat.Builder(context, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_fg)
                .setContentTitle(title)
                .setContentText(detail.isEmpty() ? "Agent 请求权限审批，点击进入放行台" : risk + " · " + detail)
                .setStyle(new NotificationCompat.BigTextStyle().bigText(
                        detail.isEmpty() ? "Agent 请求权限审批，点击进入放行台" : risk + " · " + detail))
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setCategory(NotificationCompat.CATEGORY_ALARM)
                .setAutoCancel(true)
                .setContentIntent(pi);
        nm().notify(requestId.hashCode(), b.build());
        android.util.Log.d("AgentHub", "notification posted id=" + requestId.hashCode() + " title=" + title);
    }

    void cancel(String requestId) {
        if (requestId == null || requestId.isEmpty()) return;
        nm().cancel(requestId.hashCode());
    }

    private NotificationManager nm() {
        return (NotificationManager) context.getSystemService(Context.NOTIFICATION_SERVICE);
    }
}
