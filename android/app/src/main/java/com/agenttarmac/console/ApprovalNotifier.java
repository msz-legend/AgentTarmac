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
 * Posts heads-up notifications for approval, clarification and session-end
 * events delivered over the console WS through the AgentHubBridge contract.
 */
final class ApprovalNotifier {

    static final String EXTRA_OPEN_DESK = "open_desk";
    static final String EXTRA_EVENT_TYPE = "event_type";
    static final String EXTRA_REQUEST_ID = "request_id";
    static final String EXTRA_SESSION_ID = "session_id";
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
                "Agent 事件提醒", NotificationManager.IMPORTANCE_HIGH);
        ch.setDescription("Agent 审批、澄清与会话结束事件提醒");
        ch.enableVibration(true);
        nm.createNotificationChannel(ch);
    }

    /** payload JSON: {requestId, tool, risk, command, reason} */
    void post(String json) {
        String requestId = "";
        String tool = "";
        String risk = "";
        String reason = "";
        try {
            JSONObject o = new JSONObject(json == null ? "" : json);
            requestId = o.optString("requestId", "");
            tool = o.optString("tool", "");
            risk = o.optString("risk", "");
            reason = o.optString("reason", "");
        } catch (Exception ignored) {
            // Malformed payload still deserves a generic popup.
        }
        ensureChannel(context);

        Intent open = new Intent(context, MainActivity.class);
        open.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        open.putExtra(EXTRA_OPEN_DESK, true);
        open.putExtra(EXTRA_EVENT_TYPE, "approval");
        open.putExtra(EXTRA_REQUEST_ID, requestId);
        PendingIntent pi = PendingIntent.getActivity(context,
                (requestId.hashCode()), open,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);

        String title = "待放行" + (tool.isEmpty() ? "" : " · " + tool);
        String body = reason.isEmpty()
                ? "Agent 请求权限审批，点击进入放行台"
                : (risk.isEmpty() ? reason : risk + " · " + reason);
        NotificationCompat.Builder b = new NotificationCompat.Builder(context, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(title)
                .setContentText(body)
                .setStyle(new NotificationCompat.BigTextStyle().bigText(
                        body))
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setCategory(NotificationCompat.CATEGORY_ALARM)
                .setAutoCancel(true)
                .setContentIntent(pi);
        nm().notify(requestId.hashCode(), b.build());
        android.util.Log.d("AgentTarmac", "notification posted id=" + requestId.hashCode() + " title=" + title);
    }

    /** payload JSON: {requestId,sessionId,agentKind,question,cwd} */
    void postClarification(String json) {
        String requestId = "";
        String sessionId = "";
        String question = "";
        try {
            JSONObject o = new JSONObject(json == null ? "" : json);
            requestId = o.optString("requestId", "");
            sessionId = o.optString("sessionId", "");
            question = o.optString("question", "");
        } catch (Exception ignored) {
            // Malformed payload still deserves a generic popup.
        }
        ensureChannel(context);

        Intent open = new Intent(context, MainActivity.class);
        open.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        open.putExtra(EXTRA_EVENT_TYPE, "clarification");
        open.putExtra(EXTRA_REQUEST_ID, requestId);
        open.putExtra(EXTRA_SESSION_ID, sessionId);
        int requestCode = requestId.hashCode() ^ "clarification".hashCode();
        PendingIntent pi = PendingIntent.getActivity(context, requestCode, open,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);

        String body = question.isEmpty() ? "Agent 需要澄清，点击查看问题" : question;
        NotificationCompat.Builder b = new NotificationCompat.Builder(context, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle("需要澄清")
                .setContentText(body)
                .setStyle(new NotificationCompat.BigTextStyle().bigText(body))
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setCategory(NotificationCompat.CATEGORY_MESSAGE)
                .setAutoCancel(true)
                .setContentIntent(pi);
        int id = requestId.hashCode();
        nm().notify("clarification", id, b.build());
        android.util.Log.d("AgentTarmac", "clarification posted id=" + id + " requestId=" + requestId);
    }

    /** payload JSON: {sessionId,status,agentKind,summary} */
    void postSessionEnd(String json) {
        String sessionId = "";
        String status = "";
        String agentKind = "";
        String summary = "";
        try {
            JSONObject o = new JSONObject(json == null ? "" : json);
            sessionId = o.optString("sessionId", "");
            status = o.optString("status", "");
            agentKind = o.optString("agentKind", "");
            summary = o.optString("summary", "");
        } catch (Exception ignored) {
            // Malformed payload still deserves a generic popup.
        }
        ensureChannel(context);

        Intent open = new Intent(context, MainActivity.class);
        open.setFlags(Intent.FLAG_ACTIVITY_NEW_TASK | Intent.FLAG_ACTIVITY_SINGLE_TOP);
        open.putExtra(EXTRA_EVENT_TYPE, "session_end");
        open.putExtra(EXTRA_SESSION_ID, sessionId);
        int requestCode = sessionId.hashCode() ^ "session_end".hashCode();
        PendingIntent pi = PendingIntent.getActivity(context, requestCode, open,
                PendingIntent.FLAG_UPDATE_CURRENT | PendingIntent.FLAG_IMMUTABLE);

        String title = "会话结束" + (status.isEmpty() ? "" : " · " + status);
        String body = summary.isEmpty()
                ? (agentKind.isEmpty() ? "Agent 会话已结束" : agentKind)
                : summary;
        NotificationCompat.Builder b = new NotificationCompat.Builder(context, CHANNEL_ID)
                .setSmallIcon(R.drawable.ic_stat)
                .setContentTitle(title)
                .setContentText(body)
                .setStyle(new NotificationCompat.BigTextStyle().bigText(body))
                .setPriority(NotificationCompat.PRIORITY_HIGH)
                .setCategory(NotificationCompat.CATEGORY_MESSAGE)
                .setAutoCancel(true)
                .setContentIntent(pi);
        int id = sessionId.hashCode();
        nm().notify("session_end", id, b.build());
        android.util.Log.d("AgentTarmac", "session end posted id=" + id + " sessionId=" + sessionId);
    }

    void cancel(String requestId) {
        if (requestId == null || requestId.isEmpty()) return;
        nm().cancel(requestId.hashCode());
    }

    private NotificationManager nm() {
        return (NotificationManager) context.getSystemService(Context.NOTIFICATION_SERVICE);
    }
}
