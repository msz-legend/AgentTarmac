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
import android.util.Log;
import android.text.InputType;
import android.view.Gravity;
import android.view.View;
import android.view.ViewGroup;
import android.webkit.WebBackForwardList;
import android.webkit.JsResult;
import android.webkit.WebChromeClient;
import android.webkit.WebResourceError;
import android.webkit.WebResourceResponse;
import android.webkit.WebResourceRequest;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.Button;
import android.widget.EditText;
import android.widget.FrameLayout;
import android.widget.LinearLayout;
import android.widget.TextView;
import android.widget.Toast;

import androidx.activity.result.ActivityResultLauncher;
import androidx.activity.result.contract.ActivityResultContracts;
import androidx.appcompat.app.AppCompatActivity;
import androidx.core.content.ContextCompat;

/**
 * 手机瘦客户端：一次扫码绑定后常驻 WebView，relay 入口优先、直连兜底。
 * 页面通过 "AgentHubBridge" 读取 pairing secret / 清凭据 / 触发重扫。
 */
public class MainActivity extends AppCompatActivity implements AgentHubBridge.Callbacks {

    private static final String EXTRA_PAIRING_JSON = "pairing_json";
    private static final String EXTRA_BOOTSTRAP_CODE = "bootstrap_code";
    private static final String EXTRA_OPEN_DESK = "open_desk";
    // #13: documented test entry, e.g.
    //   adb shell am start -n com.agenttarmac.console/.MainActivity --es debug_action scan
    private static final String EXTRA_DEBUG_ACTION = "debug_action";
    private static final long LOAD_TIMEOUT_MS = 8000L;

    private WebView web;
    private PairingStore store;
    private PairingStore.Pairing pairing;
    private Handler handler;
    private Runnable timeoutRunnable;
    private ActivityResultLauncher<Intent> scanLauncher;
    private ActivityResultLauncher<String> cameraPermissionLauncher;
    private AlertDialog currentDialog;
    private boolean enteringEntry;
    private boolean tryingDirect;
    // one-shot guard: after relay→direct fallback already failed, try direct→relay
    // exactly once before giving up (daemon moved to a machine the old direct
    // entry cannot reach, e.g. hub swap in relay V3).
    private boolean triedRelayAfterDirect;
    private String consoleVersion;   // last console version seen (R9 heal)
    private boolean healingConsole;  // a heal reload is in flight
    private int healsUsed;           // bounded: max 2 heal reloads per process
    private ApprovalNotifier notifier;
    private boolean openDeskOnLoad;
    private ActivityResultLauncher<String> notifyPermissionLauncher;
    private String pendingEventJson;
    // #9 in-app error shell (covers the raw Chromium error page), #10 status
    // banner, #12/#13 exported log + intent entry points.
    private FrameLayout root;
    private TextView banner;
    private LinearLayout errorShell;
    private TextView errorTitle;
    private TextView errorMessage;
    private Button errorPrimary;
    private final Runnable hideStatus = () -> {
        if (banner != null) banner.setVisibility(View.GONE);
    };
    // #8: the pairing that was in effect before the current bind attempt. It
    // is kept until the new entry actually loads a hub console, so a bad QR
    // (dead hub, wrong address) can never strand the phone on a dead page.
    private PairingStore.Pairing pendingRollback;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        store = new PairingStore(this);
        handler = new Handler(Looper.getMainLooper());

        // The custom scanner page returns either the decoded QR text (camera or gallery),
        // RESULT_DECODE_FAILED, RESULT_MANUAL_INPUT, or RESULT_CANCELED. Camera and gallery
        // share this single binding path unchanged.
        scanLauncher = registerForActivityResult(
                new ActivityResultContracts.StartActivityForResult(), result -> {
            if (result == null) {
                showError("未识别到二维码", true);
                return;
            }
            if (result.getResultCode() == QrScannerActivity.RESULT_MANUAL_INPUT) {
                showManualInput(null);
                return;
            }
            Intent data = result.getData();
            String contents = result.getResultCode() == RESULT_OK && data != null
                    ? data.getStringExtra(QrScannerActivity.EXTRA_SCAN_CONTENT) : null;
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
        // R9 (PRD v0.5): after a daemon upgrade an Honor WebView kept running
        // the OLD console JS even though the response was Cache-Control:
        // no-store — manual WebView-cache clearing was the only recovery.
        // Defense 1: never serve the entry document from the local cache;
        // every load goes to the network (the console is a single embedded
        // HTML file, so this costs one round trip).
        settings.setCacheMode(WebSettings.LOAD_NO_CACHE);
        settings.setLoadWithOverviewMode(true);
        settings.setUseWideViewPort(true);
        settings.setTextZoom(100);
        web.setOverScrollMode(View.OVER_SCROLL_NEVER);
        web.addJavascriptInterface(new AgentHubBridge(store, this), "AgentHubBridge");
        web.setWebViewClient(new WebViewClient() {
            @Override
            public void onPageFinished(WebView view, String url) {
                cancelLoadTimeout();
                // Rebind/V3: enteringEntry was only cleared on the FAILURE path,
                // so after the first successful load every later QR injection
                // (onNewIntent → bindAndLoad → loadEntry) was silently skipped
                // and the page kept the old entry forever.
                enteringEntry = false;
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
                checkConsoleVersion(view);
            }

            @Override
            public void onReceivedError(WebView view, WebResourceRequest request, WebResourceError error) {
                if (request != null && request.isForMainFrame()) {
                    AppLog.record("AgentTarmac", "main-frame error " + error.getErrorCode()
                            + " " + error.getDescription() + " url=" + request.getUrl());
                    onEntryFailed();
                }
            }

            @Override
            public void onReceivedError(WebView view, int errorCode, String description, String failingUrl) {
                AppLog.record("AgentTarmac", "main-frame error(legacy) " + errorCode
                        + " " + description + " url=" + failingUrl);
                onEntryFailed();
            }

            @Override
            public void onReceivedHttpError(WebView view, WebResourceRequest request, WebResourceResponse errorResponse) {
                if (request != null && request.isForMainFrame()
                        // #8: any 4xx/5xx main-frame response (404 hub-not-found,
                        // 502 relay offline, …) is a failed entry, not just 5xx.
                        && errorResponse.getStatusCode() >= 400) {
                    AppLog.record("AgentTarmac", "main-frame HTTP " + errorResponse.getStatusCode()
                            + " url=" + request.getUrl());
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
        root = new FrameLayout(this);
        root.addView(web, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        // #10: native status banner (connecting / connected / failed).
        banner = new TextView(this);
        banner.setTextSize(13);
        banner.setTextColor(Color.parseColor("#F3E1C8"));
        banner.setBackgroundColor(Color.parseColor("#E61C1714"));
        banner.setPadding(32, 18, 32, 18);
        banner.setGravity(Gravity.CENTER_VERTICAL);
        banner.setVisibility(View.GONE);
        if (BuildConfig.DEBUG) {
            // #15: debug builds get an entry into the test actions (tap or
            // long-press the banner; a tap is also what adb input can send).
            View.OnClickListener openDebug = v -> showDebugMenu();
            banner.setOnClickListener(openDebug);
            banner.setOnLongClickListener(v -> {
                showDebugMenu();
                return true;
            });
            banner.post(() -> setStatus("debug build：长按此处打开测试菜单", true));
        }
        FrameLayout.LayoutParams bannerParams = new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.WRAP_CONTENT);
        bannerParams.gravity = Gravity.TOP;
        root.addView(banner, bannerParams);
        // #9: in-app error shell instead of the raw Chromium error page.
        errorShell = buildErrorShell();
        errorShell.setVisibility(View.GONE);
        root.addView(errorShell, new FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT));
        setContentView(root);

        if (savedInstanceState != null) {
            web.restoreState(savedInstanceState);
            consumeNotificationIntent(getIntent());
            return;
        }
        try {
            if (!handleIntent(getIntent())) {
                PairingStore.Pairing saved = store.load();
                if (saved == null) {
                    requestScan();
                } else {
                    pairing = saved;
                    maybeRequestNotifyPermission();
                    loadEntry();
                }
            }
            consumeNotificationIntent(getIntent());
        } catch (PairingStore.StoreException e) {
            showError(e.getMessage(), true);
        }
    }

    /**
     * #13: one place for every intent-driven entry point. Returns true when the
     * intent was consumed (pairing payload, debug action or legacy bootstrap).
     */
    private boolean handleIntent(Intent intent) {
        if (intent == null) return false;
        String injected = intent.getStringExtra(EXTRA_PAIRING_JSON);
        if (injected != null && !injected.trim().isEmpty()) {
            AppLog.record("AgentTarmac", "intent pairing_json len=" + injected.length());
            try {
                bindAndLoad(PairingQR.parse(injected));
            } catch (PairingQR.ParseException e) {
                AppLog.record("AgentTarmac", "intent pairing_json rejected: " + e.getMessage());
                showError(e.getMessage(), true);
            }
            return true;
        }
        String debugAction = intent.getStringExtra(EXTRA_DEBUG_ACTION);
        if (debugAction != null && !debugAction.trim().isEmpty()) {
            AppLog.record("AgentTarmac", "intent debug_action=" + debugAction);
            handleDebugAction(debugAction.trim());
            return true;
        }
        String bootstrap = intent.getStringExtra(EXTRA_BOOTSTRAP_CODE);
        if (bootstrap != null && !bootstrap.trim().isEmpty()) {
            showManualInput("检测到旧引导码注入，扫码绑定已取代该流程；如需兜底请输入 QR JSON 或原引导码");
            return true;
        }
        return false;
    }

    /** #13/#15: documented test actions, also reachable from the debug menu. */
    private void handleDebugAction(String action) {
        switch (action) {
            case "scan":
                requestScan();
                break;
            case "manual":
                showManualInput(null);
                break;
            case "export_logs":
                exportLogs();
                break;
            case "state":
                showDebugState();
                break;
            default:
                showError("未知 debug_action：" + action + "（可用 scan/manual/export_logs/state）", true);
                break;
        }
    }

    /** #12: share the in-app ring log as plain text (no adb needed). */
    private void exportLogs() {
        String text = AppLog.export();
        Intent send = new Intent(Intent.ACTION_SEND)
                .setType("text/plain")
                .putExtra(Intent.EXTRA_SUBJECT, "AgentTarmac phone log")
                .putExtra(Intent.EXTRA_TEXT, text);
        try {
            startActivity(Intent.createChooser(send, "导出日志"));
        } catch (Exception e) {
            showError("没有可用的分享目标；日志共 " + AppLog.size() + " 行，可接 adb 导出", true);
        }
    }

    /** #13: current binding/state, never the secret itself. */
    private void showDebugState() {
        String entries = pairing == null ? "未绑定"
                : "hub=" + pairing.hubID
                        + "\nrelay=" + (isEmpty(pairing.relay) ? "-" : pairing.relay)
                        + "\ndirect=" + (isEmpty(pairing.direct) ? "-" : pairing.direct);
        String text = entries
                + "\nenteringEntry=" + enteringEntry
                + "\ntryingDirect=" + tryingDirect
                + "\npendingRollback=" + (pendingRollback != null)
                + "\nconsoleVersion=" + (consoleVersion == null ? "-" : consoleVersion)
                + "\nversion=" + BuildConfig.VERSION_NAME + " (" + BuildConfig.VERSION_CODE + ")"
                + "\ndebugBuild=" + BuildConfig.DEBUG
                + "\nlogLines=" + AppLog.size();
        dismissDialog();
        currentDialog = new AlertDialog.Builder(this)
                .setTitle("运行状态")
                .setMessage(text)
                .setPositiveButton("导出日志", (d, w) -> exportLogs())
                .setNegativeButton("关闭", null)
                .create();
        currentDialog.show();
    }

    /** #15: debug-only menu (long-press the status banner). */
    private void showDebugMenu() {
        String[] actions = {"扫码", "手动输入", "导出日志", "运行状态"};
        String[] keys = {"scan", "manual", "export_logs", "state"};
        dismissDialog();
        currentDialog = new AlertDialog.Builder(this)
                .setTitle("调试（debug build）")
                .setItems(actions, (d, which) -> handleDebugAction(keys[which]))
                .setNegativeButton("关闭", null)
                .create();
        currentDialog.show();
    }

    @Override
    protected void onResume() {
        super.onResume();
        // R6-F2: background sockets are silently dropped by vendor battery
        // managers; a half-open TCP never fires the page's onclose, so the
        // page would sit on a dead WS until a manual reload. On every
        // foreground return, force a reconnect + full state refresh.
        if (web != null) {
            setStatus("回到前台，正在唤醒连接…", false);
            web.evaluateJavascript(
                    "try{window.__agenthubWake&&__agenthubWake()}catch(e){}", null);
            // R9: a daemon upgraded while the app sat in recents leaves the
            // WebView on the old console with no page load to re-check; probe
            // the version stamp on every foreground return.
            if (pairing != null) {
                checkConsoleVersion(web);
            }
        }
    }

    // R9 defense 2 probe, step 1: from the LIVE page fetch /healthz (same
    // origin, unauthenticated) and stash "ok|<serverVersion>|<domVersion>" —
    // or "err|<domVersion>" when the daemon is unreachable or its healthz has
    // no version yet (pre-R9 daemons are skipped entirely). Two-step because
    // evaluateJavascript cannot await a Promise on older WebViews.
    private static final String CONSOLE_VERSION_PROBE_JS =
            "try{(function(){"
                    + "var d=(window.__TARMAC_BOOT__&&window.__TARMAC_BOOT__.version)||'';"
                    + "var done=false;"
                    + "var fin=function(s){if(done)return;done=true;"
                    + "  window.__TARMAC_VER_PROBE__=(s===null?'err|'+d:'ok|'+s+'|'+d);};"
                    + "var t=setTimeout(function(){fin(null)},3000);"
                    + "fetch('/healthz',{cache:'no-store'})"
                    + ".then(function(r){return r.json()})"
                    + ".then(function(j){clearTimeout(t);fin(String(j.version||''))})"
                    + ".catch(function(){clearTimeout(t);fin(null)});"
                    + "})()}catch(e){window.__TARMAC_VER_PROBE__='err|'}";

    // R9 defense 2 probe, step 2: read and clear the stash; runs ~900ms after
    // the fetch was kicked off (loopback round trip is far faster).
    private static final String CONSOLE_VERSION_READ_JS =
            "(function(){var v=window.__TARMAC_VER_PROBE__||'';"
                    + "window.__TARMAC_VER_PROBE__='';return v;})()";

    // R9 defense 2: the live page's stamp is compared against the SERVER's
    // current version (fetched from the page itself), so an upgrade that
    // happened while the app sat in recents is caught on the next foreground
    // return even though no page load occurred. On a mismatch force ONE
    // reload so a cache that ignored LOAD_NO_CACHE still converges. Logged to
    // logcat (tag AgentHub) so real-device verification has evidence.
    private void checkConsoleVersion(WebView view) {
        if (healsUsed >= 2) return;
        view.evaluateJavascript(CONSOLE_VERSION_PROBE_JS, ign ->
                handler.postDelayed(() -> {
                    if (isFinishing() || isDestroyed()) return;
                    view.evaluateJavascript(CONSOLE_VERSION_READ_JS, value -> {
                        String raw = unquote(value);
                        if (raw.isEmpty()) return;
                        String[] parts = raw.split("\\|", 3);
                        // wire format "ok|<server>|<dom>" (CONSOLE_VERSION_PROBE_JS)
                        String dom = parts.length > 2 ? parts[2] : "";
                        if ("err".equals(parts[0])) {
                            // daemon unreachable or unversioned healthz: cannot judge
                            // #8: the entry document loaded but the daemon behind it
                            // is unreachable — treat it as a failed bind.
                            if (pendingRollback != null) failEntry();
                            return;
                        }
                        String server = parts.length > 1 ? parts[1] : "";
                        if (healingConsole) {
                            if (server.isEmpty()) return; // confirm on a later probe
                            healingConsole = false;
                            if (dom.equals(server)) {
                                AppLog.record("AgentTarmac", "console version " + server
                                        + " confirmed fresh after heal");
                                return;
                            }
                            AppLog.record("AgentTarmac", "console heal: still stale (" + dom
                                    + " vs " + server + "), retrying");
                            healsUsed++;
                            healingConsole = true;
                            view.reload();
                            return;
                        }
                        if (dom.isEmpty()) {
                            // #8: HTTP 200 but not a hub console page (relay
                            // offline portal, wrong hub, captive portal…).
                            if (pendingRollback != null && consoleVersion == null) {
                                AppLog.record("AgentTarmac", "entry loaded a non-console page; restoring previous pairing");
                                failEntry();
                                return;
                            }
                            if (consoleVersion == null) {
                                return; // not a hub console page yet (portal/error)
                            }
                            // We had a console before but this page has no stamp:
                            // error page or a pre-versioning build. Recover with one
                            // bounded reload.
                            AppLog.record("AgentTarmac", "console page lost version stamp;"
                                    + " reload once to recover");
                            healsUsed++;
                            healingConsole = true;
                            view.reload();
                            return;
                        }
                        // The new entry is a real hub console: the bind is good.
                        // Guard on the URL so a still-loaded OLD console cannot
                        // clear the rollback before the new entry finishes.
                        if (pendingRollback != null && onBoundEntry(view)) {
                            pendingRollback = null;
                        }
                        consoleVersion = dom;
                        hideShell();
                        setStatus("已连接 " + dom, false);
                        if (server.equals(dom)) return;
                        AppLog.record("AgentTarmac", "console version changed " + dom + " -> " + server
                                + "; reload once to drop stale cache");
                        healsUsed++;
                        healingConsole = true;
                        view.reload();
                    });
                }, 900));
    }

    /** Strips the JS-string quotes evaluateJavascript wraps results in. */
    private static String unquote(String v) {
        if (v == null) return "";
        v = v.trim();
        if (v.isEmpty() || v.equals("null")) return "";
        if (v.length() >= 2 && v.startsWith("\"") && v.endsWith("\"")) {
            return v.substring(1, v.length() - 1);
        }
        return v;
    }

    /** True when the WebView is showing one of the entries of the current pairing. */
    private boolean onBoundEntry(WebView view) {
        if (pairing == null || view == null) return false;
        String cur = view.getUrl();
        if (cur == null || cur.isEmpty()) return false;
        return (!isEmpty(pairing.direct) && cur.startsWith(pairing.direct))
                || (!isEmpty(pairing.relay) && cur.startsWith(pairing.relay));
    }

    @Override
    protected void onNewIntent(Intent intent) {
        super.onNewIntent(intent);
        setIntent(intent);
        consumeNotificationIntent(intent);
        // V3 fix: a QR injected while the activity is already running must not
        // be ignored — the page would stay on the previous entry (possibly a
        // dead direct one) and retry ERR_EMPTY_RESPONSE forever.
        String injected = intent.getStringExtra(EXTRA_PAIRING_JSON);
        AppLog.record("AgentTarmac", "onNewIntent: injected=" + (injected == null ? "null" : "len=" + injected.length()));
        if (injected != null && !injected.trim().isEmpty()) {
            try {
                PairingStore.Pairing p = PairingQR.parse(injected.trim());
                AppLog.record("AgentTarmac", "onNewIntent: parsed hub=" + p.hubID + " relay=" + p.relay);
                bindAndLoad(p);
            } catch (PairingQR.ParseException e) {
                AppLog.record("AgentTarmac", "onNewIntent: parse FAILED " + e.getMessage());
                showError(e.getMessage(), true);
            }
        } else if (intent.getStringExtra(EXTRA_DEBUG_ACTION) != null) {
            handleDebugAction(intent.getStringExtra(EXTRA_DEBUG_ACTION).trim());
        }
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
        PairingStore.Pairing previous = null;
        try {
            previous = store.load();
        } catch (PairingStore.StoreException ignored) {
            // Corrupt previous binding: nothing worth restoring.
        }
        try {
            AppLog.record("AgentTarmac", "bindAndLoad: hub=" + parsed.hubID
                    + " relay=" + (isEmpty(parsed.relay) ? "-" : parsed.relay)
                    + " direct=" + (isEmpty(parsed.direct) ? "-" : parsed.direct)
                    + " enteringEntry=" + enteringEntry);
            store.save(parsed);
            pairing = parsed;
            pendingRollback = previous;
            tryingDirect = false;
            triedRelayAfterDirect = false;
            loadEntry();
        } catch (PairingStore.StoreException e) {
            showError(e.getMessage(), true);
        }
    }

    private void loadEntry() {
        if (pairing == null || enteringEntry) {
            AppLog.record("AgentTarmac", "loadEntry: skipped pairing=" + (pairing != null) + " enteringEntry=" + enteringEntry);
            return;
        }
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
        hideShell();
        setStatus("正在连接" + (tryingDirect ? "直连" : " relay") + "…", true);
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
        if (tryingDirect && !isEmpty(pairing.relay) && !triedRelayAfterDirect) {
            triedRelayAfterDirect = true;
            tryingDirect = false;
            loadEntry();
            return;
        }
        failEntry();
    }

    // #8: a failed entry must not leave the new pairing persisted. Restore the
    // previous good one and offer a one-tap way back; only when there was no
    // previous pairing do we show the plain error dialog.
    private void failEntry() {
        PairingStore.Pairing restored = pendingRollback;
        if (restored != null) {
            pendingRollback = null;
            try {
                store.save(restored);
            } catch (PairingStore.StoreException e) {
                AppLog.record(e, "rollback save failed");
            }
            pairing = restored;
            AppLog.record("AgentTarmac", "entry failed; restored previous pairing");
            setStatus("新配对不可达，已恢复上一份可用配对", true);
            showRestored();
            return;
        }
        AppLog.record("AgentTarmac", "entry failed; no previous pairing to restore");
        setStatus("连接失败", true);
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
        scanLauncher.launch(new Intent(this, QrScannerActivity.class));
    }

    private void showError(String message, boolean allowRescan) {
        AppLog.record("AgentTarmac", "error: " + message);
        showShell("连接失败", message,
                allowRescan ? null : "重试",
                allowRescan ? null : () -> {
                    tryingDirect = false;
                    triedRelayAfterDirect = false;
                    loadEntry();
                });
    }

    private void showRestored() {
        showShell("连接失败", "新配对不可达，已恢复上一份可用配对。",
                "回到上一配对", () -> {
                    tryingDirect = false;
                    triedRelayAfterDirect = false;
                    loadEntry();
                });
    }

    // #9: the shell is a native overlay on top of the WebView, so a failed
    // load never leaves the user staring at the raw Chromium error page.
    private LinearLayout buildErrorShell() {
        LinearLayout box = new LinearLayout(this);
        box.setOrientation(LinearLayout.VERTICAL);
        box.setGravity(Gravity.CENTER_HORIZONTAL);
        box.setBackgroundColor(Color.parseColor("#FA1C1714"));
        int pad = (int) (28 * getResources().getDisplayMetrics().density);
        box.setPadding(pad, pad * 2, pad, pad);
        errorTitle = new TextView(this);
        errorTitle.setTextSize(22);
        errorTitle.setTextColor(Color.parseColor("#F3E1C8"));
        errorMessage = new TextView(this);
        errorMessage.setTextSize(16);
        errorMessage.setTextColor(Color.parseColor("#CBBBA6"));
        errorMessage.setPadding(0, pad / 2, 0, pad);
        errorPrimary = new Button(this);
        Button rescan = new Button(this);
        rescan.setText("重新扫码");
        rescan.setOnClickListener(v -> requestScan());
        Button manual = new Button(this);
        manual.setText("手动输入");
        manual.setOnClickListener(v -> showManualInput(null));
        Button logs = new Button(this);
        logs.setText("导出日志");
        logs.setOnClickListener(v -> exportLogs());
        box.addView(errorTitle);
        box.addView(errorMessage);
        box.addView(errorPrimary);
        box.addView(rescan);
        box.addView(manual);
        box.addView(logs);
        return box;
    }

    private void showShell(String title, String message, String primaryLabel, Runnable primaryAction) {
        dismissDialog();
        if (errorShell == null) return;
        errorTitle.setText(title);
        errorMessage.setText(message);
        if (primaryLabel == null || primaryAction == null) {
            errorPrimary.setVisibility(View.GONE);
        } else {
            errorPrimary.setVisibility(View.VISIBLE);
            errorPrimary.setText(primaryLabel);
            errorPrimary.setOnClickListener(v -> primaryAction.run());
        }
        errorShell.setVisibility(View.VISIBLE);
    }

    private void hideShell() {
        if (errorShell != null) errorShell.setVisibility(View.GONE);
    }

    // #10: native status banner; sticky messages stay until replaced.
    private void setStatus(String text, boolean sticky) {
        if (banner == null) return;
        banner.setText(text);
        banner.setVisibility(View.VISIBLE);
        handler.removeCallbacks(hideStatus);
        if (!sticky) handler.postDelayed(hideStatus, 2500);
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
                        ? "adb shell am start -n " + getPackageName()
                                + "/.MainActivity --es pairing_json '<QR JSON>'"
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
            android.util.Log.d("AgentTarmac", "notifyApproval called, json=" + payloadJson);
            notifier.post(payloadJson);
        });
    }

    @Override
    public void cancelApproval(String requestId) {
        handler.post(() -> {
            android.util.Log.d("AgentTarmac", "cancelApproval called, id=" + requestId);
            notifier.cancel(requestId);
        });
    }

    @Override
    public void notifyClarification(String payloadJson) {
        handler.post(() -> {
            android.util.Log.d("AgentTarmac", "notifyClarification called, json=" + payloadJson);
            notifier.postClarification(payloadJson);
        });
    }

    @Override
    public void notifySessionEnd(String payloadJson) {
        handler.post(() -> {
            android.util.Log.d("AgentTarmac", "notifySessionEnd called, json=" + payloadJson);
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
