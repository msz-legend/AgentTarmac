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
                        // #8: any 4xx/5xx main-frame response (404 hub-not-found,
                        // 502 relay offline, …) is a failed entry, not just 5xx.
                        && errorResponse.getStatusCode() >= 400) {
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
                                Log.i("AgentHub", "console version " + server
                                        + " confirmed fresh after heal");
                                return;
                            }
                            Log.i("AgentHub", "console heal: still stale (" + dom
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
                                Log.i("AgentHub", "entry loaded a non-console page; restoring previous pairing");
                                failEntry();
                                return;
                            }
                            if (consoleVersion == null) {
                                return; // not a hub console page yet (portal/error)
                            }
                            // We had a console before but this page has no stamp:
                            // error page or a pre-versioning build. Recover with one
                            // bounded reload.
                            Log.i("AgentHub", "console page lost version stamp;"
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
                        if (server.equals(dom)) return;
                        Log.i("AgentHub", "console version changed " + dom + " -> " + server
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
        Log.i("AgentHub", "onNewIntent: injected=" + (injected == null ? "null" : "len=" + injected.length()));
        if (injected != null && !injected.trim().isEmpty()) {
            try {
                PairingStore.Pairing p = PairingQR.parse(injected.trim());
                Log.i("AgentHub", "onNewIntent: parsed hub=" + p.hubID + " relay=" + p.relay);
                bindAndLoad(p);
            } catch (PairingQR.ParseException e) {
                Log.i("AgentHub", "onNewIntent: parse FAILED " + e.getMessage());
                showError(e.getMessage(), true);
            }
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
            Log.i("AgentHub", "bindAndLoad: saving pairing, enteringEntry=" + enteringEntry);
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
            Log.i("AgentHub", "loadEntry: skipped pairing=" + (pairing != null) + " enteringEntry=" + enteringEntry);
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
                Log.e("AgentHub", "rollback save failed", e);
            }
            pairing = restored;
            showRestored();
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
        scanLauncher.launch(new Intent(this, QrScannerActivity.class));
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
                triedRelayAfterDirect = false;
                loadEntry();
            });
        }
        currentDialog = builder.create();
        currentDialog.show();
    }

    private void showRestored() {
        dismissDialog();
        currentDialog = new AlertDialog.Builder(this)
                .setTitle("连接失败")
                .setMessage("新配对不可达，已恢复上一份可用配对。")
                .setCancelable(false)
                .setPositiveButton("回到上一配对", (d, w) -> {
                    tryingDirect = false;
                    triedRelayAfterDirect = false;
                    loadEntry();
                })
                .setNeutralButton("重新扫码", (d, w) -> requestScan())
                .setNegativeButton("手动输入", (d, w) -> showManualInput(null))
                .create();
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
