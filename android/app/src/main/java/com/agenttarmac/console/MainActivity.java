package com.agenttarmac.console;

import android.Manifest;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.pm.PackageManager;
import android.graphics.Color;
import android.os.Build;
import android.os.Bundle;
import android.os.Handler;
import android.os.Looper;
import android.text.InputType;
import android.view.View;
import android.webkit.WebBackForwardList;
import android.webkit.JsResult;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceResponse;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.EditText;
import android.widget.LinearLayout;
import android.widget.Toast;

import androidx.activity.result.ActivityResultLauncher;
import androidx.activity.result.contract.ActivityResultContracts;
import androidx.appcompat.app.AppCompatActivity;
import androidx.core.content.ContextCompat;

import com.journeyapps.barcodescanner.ScanContract;
import com.journeyapps.barcodescanner.ScanOptions;

/**
 * 手机瘦客户端：一次扫码绑定后常驻 WebView，relay 入口优先、直连兜底。
 * 页面通过 "AgentHubBridge" 读取 pairing secret / 清凭据 / 触发重扫。
 */
public class MainActivity extends AppCompatActivity implements AgentHubBridge.Callbacks {

    private static final String EXTRA_PAIRING_JSON = "pairing_json";
    private static final String EXTRA_BOOTSTRAP_CODE = "bootstrap_code";
    private static final String EXTRA_OPEN_DESK = "open_desk";
    private static final long LOAD_TIMEOUT_MS = 8000L;

    private WebView web;
    private PairingStore store;
    private PairingStore.Pairing pairing;
    private Handler handler;
    private Runnable timeoutRunnable;
    private ActivityResultLauncher<ScanOptions> scanLauncher;
    private ActivityResultLauncher<String> cameraPermissionLauncher;
    private AlertDialog currentDialog;
    private boolean enteringEntry;
    private boolean tryingDirect;
    private ApprovalNotifier notifier;
    private boolean openDeskOnLoad;
    private ActivityResultLauncher<String> notifyPermissionLauncher;
    private String pendingEventJson;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        store = new PairingStore(this);
        handler = new Handler(Looper.getMainLooper());

        scanLauncher = registerForActivityResult(new ScanContract(), result -> {
            String contents = result == null ? null : result.getContents();
            if (contents == null || contents.trim().isEmpty()) {
                showError("未识别到二维码", true);
                return;
            }
            try {
                bindAndLoad(PairingQR.parse(contents.trim()));
            } catch (PairingQR.ParseException e) {
                showError(e.getMessage(), true);
            }
        });
        cameraPermissionLauncher = registerForActivityResult(
                new ActivityResultContracts.RequestPermission(), granted -> {
                    if (Boolean.TRUE.equals(granted)) {
                        launchScanner();
                    } else {
                        showError("需要相机权限才能扫码；可用 adb 注入 QR JSON", true);
                    }
                });
        notifyPermissionLauncher = registerForActivityResult(
                new ActivityResultContracts.RequestPermission(), granted -> {
                    // Denied: the in-app badges still work; popups stay silent.
                });
        notifier = new ApprovalNotifier(this);
        ApprovalNotifier.ensureChannel(this);

        web = new WebView(this);
        web.setBackgroundColor(Color.parseColor("#1c1714"));
        WebSettings settings = web.getSettings();
        settings.setJavaScriptEnabled(true);
        settings.setDomStorageEnabled(true);
        settings.setLoadWithOverviewMode(true);
        settings.setUseWideViewPort(true);
        settings.setTextZoom(100);
        web.setOverScrollMode(View.OVER_SCROLL_NEVER);
        web.addJavascriptInterface(new AgentHubBridge(store, this), "AgentHubBridge");
        web.setWebViewClient(new WebViewClient() {
            @Override
            public void onPageFinished(WebView view, String url) {
                cancelLoadTimeout();
                if (openDeskOnLoad) {
                    openDeskOnLoad = false;
                    view.evaluateJavascript(
                            "try{setView('desk')}catch(e){}", null);
                }
                if (pendingEventJson != null) {
                    String script = pendingEventJson;
                    pendingEventJson = null;
                    view.evaluateJavascript(script, null);
                }
            }

            @Override
            public void onReceivedError(WebView view, WebResourceRequest request, WebResourceError error) {
                if (request != null && request.isForMainFrame()) {
                    onEntryFailed();
                }
            }

            @Override
            public void onReceivedError(WebView view, int errorCode, String description, String failingUrl) {
                onEntryFailed();
            }

            @Override
            public void onReceivedHttpError(WebView view, WebResourceRequest request, WebResourceResponse errorResponse) {
                if (request != null && request.isForMainFrame()
                        && errorResponse.getStatusCode() >= 500) {
                    onEntryFailed();
                }
            }
        });
        // Without a WebChromeClient the default WebView silently drops
        // window.confirm()/alert() (onJsConfirm returns false). On-device
        // audit acc-c13/c14: the config "删除" link did nothing because its
        // confirm never appeared. Render JS dialogs as native AlertDialogs
        // so destructive confirmations work for configs, rules and channels.
        web.setWebChromeClient(new WebChromeClient() {
            @Override
            public boolean onJsAlert(WebView view, String url, String message, JsResult result) {
                if (isFinishing() || isDestroyed()) { result.cancel(); return true; }
                new AlertDialog.Builder(MainActivity.this)
                        .setMessage(message)
                        .setPositiveButton(android.R.string.ok, (d, w) -> result.confirm())
                        .setOnCancelListener(d -> result.cancel())
                        .show();
                return true;
            }

            @Override
            public boolean onJsConfirm(WebView view, String url, String message, JsResult result) {
                if (isFinishing() || isDestroyed()) { result.cancel(); return true; }
                new AlertDialog.Builder(MainActivity.this)
                        .setMessage(message)
                        .setPositiveButton(android.R.string.ok, (d, w) -> result.confirm())
                        .setNegativeButton(android.R.string.cancel, (d, w) -> result.cancel())
                        .setOnCancelListener(d -> result.cancel())
                        .show();
                return true;
            }
        });
        setContentView(web);

        if (savedInstanceState != null) {
            web.restoreState(savedInstanceState);
            consumeNotificationIntent(getIntent());
            return;
        }
        Intent intent = getIntent();
        if (intent != null) {
            String injected = intent.getStringExtra(EXTRA_PAIRING_JSON);
            if (injected != null && !injected.trim().isEmpty()) {
                try {
                    bindAndLoad(PairingQR.parse(injected.trim()));
                    return;
                } catch (PairingQR.ParseException e) {
                    showError(e.getMessage(), true);
                    return;
                }
            }
            String bootstrap = intent.getStringExtra(EXTRA_BOOTSTRAP_CODE);
            if (bootstrap != null && !bootstrap.trim().isEmpty()) {
                showManualInput("检测到旧引导码注入，扫码绑定已取代该流程；如需兜底请输入 QR JSON 或原引导码");
                return;
            }
        }
        try {
            PairingStore.Pairing saved = store.load();
            if (saved == null) {
                requestScan();
            } else {
                pairing = saved;
                maybeRequestNotifyPermission();
                loadEntry();
            }
            consumeNotificationIntent(getIntent());
        } catch (PairingStore.StoreException e) {
            showError(e.getMessage(), true);
        }
    }

    @Override
    protected void onResume() {
        super.onResume();
        // R6-F2: background sockets are silently dropped by vendor battery
        // managers; a half-open TCP never fires the page's onclose, so the
        // page would sit on a dead WS until a manual reload. On every
        // foreground return, force a reconnect + full state refresh.
        if (web != null) {
            web.evaluateJavascript(
                    "try{window.__agenthubWake&&__agenthubWake()}catch(e){}", null);
        }
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        consumeNotificationIntent(intent);
    }

    /** Notification tap lands here: route by event type and stay idempotent. */
    private void consumeNotificationIntent(Intent intent) {
        if (intent == null) return;
        String eventType = intent.getStringExtra(ApprovalNotifier.EXTRA_EVENT_TYPE);
        if (eventType == null || eventType.isEmpty()) {
            eventType = "approval";
        }
        if ("approval".equals(eventType)) {
            consumeOpenDesk(intent);
        } else if ("clarification".equals(eventType)) {
            String requestId = intent.getStringExtra(ApprovalNotifier.EXTRA_REQUEST_ID);
            if (!isEmpty(requestId)) {
                runOnPageReady("try{window.__agenthubOpenClarification&&__agenthubOpenClarification("
                        + jsString(requestId) + ")}catch(e){}");
            }
        } else if ("session_end".equals(eventType)) {
            String sessionId = intent.getStringExtra(ApprovalNotifier.EXTRA_SESSION_ID);
            if (!isEmpty(sessionId)) {
                runOnPageReady("try{window.__agenthubOpenSession&&__agenthubOpenSession("
                        + jsString(sessionId) + ")}catch(e){}");
            }
        }
    }

    private void consumeOpenDesk(Intent intent) {
        if (intent != null && intent.getBooleanExtra(EXTRA_OPEN_DESK, false)) {
            intent.removeExtra(EXTRA_OPEN_DESK);
            openDeskOnLoad = true;
            if (web != null && web.getProgress() >= 100) {
                openDeskOnLoad = false;
                web.evaluateJavascript("try{setView('desk')}catch(e){}", null);
            }
        }
    }

    private void runOnPageReady(String script) {
        if (web != null && web.getProgress() >= 100) {
            web.evaluateJavascript(script, null);
        } else {
            pendingEventJson = script;
        }
    }

    private static String jsString(String value) {
        StringBuilder sb = new StringBuilder(value.length() + 2).append('\'');
        for (int i = 0; i < value.length(); i++) {
            char c = value.charAt(i);
            switch (c) {
                case '\\': sb.append("\\\\"); break;
                case '\'': sb.append("\\'"); break;
                case '"': sb.append("\\\""); break;
                case '\n': sb.append("\\n"); break;
                case '\r': sb.append("\\r"); break;
                case '\t': sb.append("\\t"); break;
                default:
                    if (c < 0x20) {
                        sb.append(String.format("\\u%04x", (int) c));
                    } else {
                        sb.append(c);
                    }
            }
        }
        return sb.append('\'').toString();
    }

    private void maybeRequestNotifyPermission() {
        if (Build.VERSION.SDK_INT >= 33
                && ContextCompat.checkSelfPermission(this, Manifest.permission.POST_NOTIFICATIONS)
                        != PackageManager.PERMISSION_GRANTED) {
            notifyPermissionLauncher.launch(Manifest.permission.POST_NOTIFICATIONS);
        }
    }

    private void bindAndLoad(PairingStore.Pairing parsed) {
        try {
            store.save(parsed);
            pairing = parsed;
            tryingDirect = false;
            loadEntry();
        } catch (PairingStore.StoreException e) {
            showError(e.getMessage(), true);
        }
    }

    private void loadEntry() {
        if (pairing == null || enteringEntry) return;
        String url = tryingDirect ? pairing.direct : pairing.relay;
        if (isEmpty(url)) {
            tryingDirect = true;
            url = pairing.direct;
        }
        if (isEmpty(url)) {
            showError("二维码未提供入口地址", true);
            return;
        }
        enteringEntry = true;
        cancelLoadTimeout();
        timeoutRunnable = this::onEntryFailed;
        handler.postDelayed(timeoutRunnable, LOAD_TIMEOUT_MS);
        web.stopLoading();
        web.loadUrl(url);
    }

    private void onEntryFailed() {
        if (!enteringEntry) return;
        cancelLoadTimeout();
        enteringEntry = false;
        if (!tryingDirect && !isEmpty(pairing.direct)) {
            tryingDirect = true;
            loadEntry();
            return;
        }
        showError("控制台入口不可达（relay 与直连均失败）。请确认 daemon 已启动、relay 已拨入；必要时重新扫码。", true);
    }

    private void scheduleTimeout() {
        enteringEntry = true;
        timeoutRunnable = this::onEntryFailed;
        handler.postDelayed(timeoutRunnable, LOAD_TIMEOUT_MS);
    }

    private void cancelLoadTimeout() {
        if (timeoutRunnable != null) {
            handler.removeCallbacks(timeoutRunnable);
            timeoutRunnable = null;
        }
    }

    private void requestScan() {
        dismissDialog();
        if (ContextCompat.checkSelfPermission(this, Manifest.permission.CAMERA)
                == PackageManager.PERMISSION_GRANTED) {
            launchScanner();
        } else if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.M) {
            cameraPermissionLauncher.launch(Manifest.permission.CAMERA);
        } else {
            showError("设备不支持动态申请相机权限，请用 adb 注入 QR JSON", true);
        }
    }

    private void launchScanner() {
        ScanOptions options = new ScanOptions()
                .setDesiredBarcodeFormats(ScanOptions.QR_CODE)
                .setPrompt("扫描 daemon 控制台二维码")
                .setBeepEnabled(false)
                .setOrientationLocked(false);
        scanLauncher.launch(options);
    }

    private void showError(String message, boolean allowRescan) {
        dismissDialog();
        AlertDialog.Builder builder = new AlertDialog.Builder(this)
                .setTitle("连接失败")
                .setMessage(message)
                .setCancelable(false)
                .setPositiveButton("重新扫码", (d, w) -> requestScan())
                .setNeutralButton("手动输入", (d, w) -> showManualInput(null))
                .setNegativeButton("退出", (d, w) -> finish());
        if (!allowRescan) {
            builder.setPositiveButton("重试", (d, w) -> {
                tryingDirect = false;
                loadEntry();
            });
        }
        currentDialog = builder.create();
        currentDialog.show();
    }

    private void showManualInput(String hint) {
        dismissDialog();
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setPadding(48, 24, 48, 0);
        EditText input = new EditText(this);
        input.setHint("粘贴 QR JSON（或原引导码，仅兜底）");
        input.setInputType(InputType.TYPE_CLASS_TEXT | InputType.TYPE_TEXT_FLAG_MULTI_LINE);
        box.addView(input);
        currentDialog = new AlertDialog.Builder(this)
                .setTitle("手动绑定")
                .setMessage(hint == null
                        ? "adb shell am start -n com.agenttarmac.console/.MainActivity --es pairing_json '<QR JSON>'"
                        : hint)
                .setView(box)
                .setCancelable(false)
                .setPositiveButton("连接", (d, w) -> {
                    String text = input.getText().toString().trim();
                    if (text.startsWith("{")) {
                        try {
                            bindAndLoad(PairingQR.parse(text));
                        } catch (PairingQR.ParseException e) {
                            showError(e.getMessage(), true);
                        }
                    } else if (!text.isEmpty()) {
                        showError("引导码仅作为兜底提示：请改用 daemon 下发的 QR JSON 完成绑定", true);
                    } else {
                        showManualInput(hint);
                    }
                })
                .setNegativeButton("重新扫码", (d, w) -> requestScan())
                .create();
        currentDialog.show();
    }

    private void dismissDialog() {
        if (currentDialog != null && currentDialog.isShowing()) {
            currentDialog.dismiss();
        }
        currentDialog = null;
    }

    private static boolean isEmpty(String value) {
        return value == null || value.trim().isEmpty();
    }

    @Override
    public void clearSecret() {
        handler.post(() -> {
            dismissDialog();
            Toast.makeText(this, "本地绑定已清除，请重新扫码", Toast.LENGTH_LONG).show();
        });
    }

    @Override
    public void requestRescan() {
        handler.post(this::requestScan);
    }

    @Override
    public void notifyApproval(String payloadJson) {
        handler.post(() -> {
            android.util.Log.d("AgentHub", "notifyApproval called, json=" + payloadJson);
            notifier.post(payloadJson);
        });
    }

    @Override
    public void cancelApproval(String requestId) {
        handler.post(() -> {
            android.util.Log.d("AgentHub", "cancelApproval called, id=" + requestId);
            notifier.cancel(requestId);
        });
    }

    @Override
    public void notifyClarification(String payloadJson) {
        handler.post(() -> {
            android.util.Log.d("AgentHub", "notifyClarification called, json=" + payloadJson);
            notifier.postClarification(payloadJson);
        });
    }

    @Override
    public void notifySessionEnd(String payloadJson) {
        handler.post(() -> {
            android.util.Log.d("AgentHub", "notifySessionEnd called, json=" + payloadJson);
            notifier.postSessionEnd(payloadJson);
        });
    }

    @Override
    public void onBackPressed() {
        WebBackForwardList list = web.copyBackForwardList();
        if (list != null && web.canGoBack()) {
            web.goBack();
        } else {
            super.onBackPressed();
        }
    }

    @Override
    protected void onSaveInstanceState(Bundle outState) {
        super.onSaveInstanceState(outState);
        web.saveState(outState);
    }

    @Override
    protected void onDestroy() {
        cancelLoadTimeout();
        dismissDialog();
        if (web != null) web.destroy();
        super.onDestroy();
    }
}
