package com.agenttarmac.console;

import android.app.Activity;
import android.app.AlertDialog;
import android.content.Intent;
import android.content.SharedPreferences;
import android.graphics.Color;
import android.os.Bundle;
import android.view.View;
import android.webkit.WebBackForwardList;
import android.webkit.WebSettings;
import android.webkit.WebView;
import android.webkit.WebViewClient;
import android.widget.EditText;
import android.widget.LinearLayout;

/**
 * 瘦客户端（Phase A+）：全屏 WebView 指向 adb reverse 出来的本机控制台。
 *
 * 进入方式（用户要求「打开就自动进入，不要粘贴 token」）：
 *  - 首次启动弹一次原生输入框要一次性引导码（或 adb am start --es bootstrap_code 注入），
 *    存进应用私有 SharedPreferences，绝不经控制台剪贴板；
 *  - 每次页面加载完，若控制台弹出登录层（#authOverlay 未隐藏），原生侧自动
 *    把引导码填进 #authCode 并点「进入放行台」，换来的长期 token 落在
 *    WebView localStorage（P0-3 语义）——之后每次打开直接进态势页；
 *  - 引导码是一次性的：自动登录失败（#authError 有字）就清掉存码重新弹框。
 */
public class MainActivity extends Activity {

    private static final String CONSOLE_URL = "http://127.0.0.1:8799/";
    private static final String PREFS = "console";
    private static final String KEY_CODE = "bootstrap_code";

    private WebView web;
    private SharedPreferences prefs;
    private boolean autoEntering = false;

    @Override
    protected void onCreate(Bundle savedInstanceState) {
        super.onCreate(savedInstanceState);
        prefs = getSharedPreferences(PREFS, MODE_PRIVATE);
        handleIntentCode(getIntent());
        web = new WebView(this);
        web.setBackgroundColor(Color.parseColor("#1c1714"));
        WebSettings s = web.getSettings();
        s.setJavaScriptEnabled(true);
        s.setDomStorageEnabled(true);          // P0-3: token 迁 localStorage
        s.setDatabaseEnabled(true);
        s.setLoadWithOverviewMode(true);
        s.setUseWideViewPort(true);
        s.setTextZoom(100);                    // 跟随系统字体缩放会挤破控制台布局
        web.setWebViewClient(new WebViewClient() {
            @Override
            public void onPageFinished(WebView v, String url) {
                autoEnter();
            }
        });
        web.setOverScrollMode(View.OVER_SCROLL_NEVER);
        setContentView(web);
        if (savedInstanceState != null) {
            web.restoreState(savedInstanceState);
        } else {
            web.loadUrl(CONSOLE_URL);
        }
    }

    /** adb shell am start -n … --es bootstrap_code XXXX-XXXX 可直接注入。 */
    private void handleIntentCode(Intent intent) {
        if (intent == null) return;
        String code = intent.getStringExtra("bootstrap_code");
        if (code != null && !code.trim().isEmpty()) {
            prefs.edit().putString(KEY_CODE, code.trim()).apply();
        }
    }

    private static final String TRY_ENTER_JS =
        "(function(){" +
        "  var ov=document.getElementById('authOverlay');" +
        "  if(!ov||ov.classList.contains('hidden'))return 'already-in';" +
        "  var err=document.getElementById('authError');" +
        "  if(err&&err.textContent)return JSON.stringify({stop:true,err:err.textContent});" +
        "  var code=window.__AH_BOOTSTRAP__||'';" +
        "  if(!code)return 'no-code';" +
        "  var inp=document.getElementById('authCode');" +
        "  if(inp)inp.value=code;" +
        "  var btn=document.getElementById('btnAuthSubmit');" +
        "  if(btn)btn.click();" +
        "  return 'submitted';" +
        "})()";

    private static final String RECHECK_JS =
        "(function(){" +
        "  var ov=document.getElementById('authOverlay');" +
        "  if(!ov||ov.classList.contains('hidden'))return JSON.stringify({in:true,err:''});" +
        "  var err=document.getElementById('authError');" +
        "  return JSON.stringify({in:false,err:(err&&err.textContent)||''});" +
        "})()";

    /** 同一个引导码只提交一次；提交后只复查，绝不再点提交（服务端 5 次失败锁 15 分钟）。 */
    private boolean awaitingAuthResponse = false;

    /**
     * 页面加载完不一定马上弹登录层（要等 WS unauthorized），所以轮询尝试：
     * 弹层出现 → 填码提交；提交后 2s 复查。服务端报错（码已烧毁/被锁）即停并清码。
     */
    private void autoEnterLoop(final int attempt) {
        if (attempt > 20) { autoEntering = false; return; }
        if (awaitingAuthResponse) { web.postDelayed(this::verifyEntered, 0); return; }
        String code = prefs.getString(KEY_CODE, "");
        web.evaluateJavascript("window.__AH_BOOTSTRAP__=" + quote(code) + ";" + TRY_ENTER_JS, value -> {
            String v = value == null ? "" : value;
            if (v.contains("already-in")) { autoEntering = false; return; }
            if (v.contains("\"stop\"")) { authRejected(code, extractJsErr(v)); return; }
            if (v.contains("submitted")) {
                awaitingAuthResponse = true;
                web.postDelayed(this::verifyEntered, 2000);
                return;
            }
            // 弹层还没出现（no-code 分支）：1s 后再看。
            web.postDelayed(() -> autoEnterLoop(attempt + 1), 1000);
        });
    }

    private void verifyEntered() {
        web.evaluateJavascript(RECHECK_JS, value -> {
            String v = value == null ? "" : value;
            if (v.contains("\"in\":true")) { awaitingAuthResponse = false; autoEntering = false; return; }
            String err = extractJsErr(v);
            if (!err.isEmpty()) { awaitingAuthResponse = false; authRejected(prefs.getString(KEY_CODE, ""), err); return; }
            if (++verifyPolls > 15) { awaitingAuthResponse = false; autoEntering = false; return; }
            // 还在等服务端响应：只复查，不再提交。
            web.postDelayed(this::verifyEntered, 2000);
        });
    }

    private int verifyPolls = 0;

    /** 服务端拒绝了当前引导码：清掉存码，弹框要新的（同一码绝不重试）。 */
    private void authRejected(String code, String err) {
        if (code != null && !code.isEmpty()) prefs.edit().remove(KEY_CODE).apply();
        awaitingAuthResponse = false;
        autoEntering = false;
        askForCode("自动登录未成功：" + (err.isEmpty() ? "引导码已失效" : err)
                + "。请输入 daemon 新打印的一次性引导码");
    }

    /** 从 evaluateJavascript 返回的 JSON 字符串里抠出 err 字段文本（粗糙但够用）。 */
    private static String extractJsErr(String v) {
        if (v == null) return "";
        v = v.replace("\\\"", "\""); // evaluateJavascript 返回的是 JSON 序列化值，先去掉引号转义
        int k = v.indexOf("\"err\":\"");
        if (k < 0) return "";
        int s = k + 7, e = v.indexOf('"', s);
        if (e < 0 || e <= s) return "";
        return v.substring(s, e).replace("\\n", " ");
    }

    /** 页面加载完后启动自动进入流程。 */
    private void autoEnter() {
        if (autoEntering) return;
        autoEntering = true;
        awaitingAuthResponse = false; // 新页面加载，上一轮的提交状态作废
        autoEnterLoop(0);
    }

    private void askForCode(String hint) {
        LinearLayout box = new LinearLayout(this);
        box.setPadding(48, 24, 48, 0);
        box.setOrientation(LinearLayout.VERTICAL);
        final EditText input = new EditText(this);
        input.setHint("XXXX-XXXX");
        input.setSingleLine(true);
        box.addView(input);
        AlertDialog dlg = new AlertDialog.Builder(this)
                .setTitle("连接本机控制台")
                .setMessage(hint != null ? hint
                        : "输入 daemon 启动时打印的一次性引导码（只需一次，之后打开即自动进入）")
                .setView(box)
                .setCancelable(false)
                .setPositiveButton("连接", (d, w) -> {
                    String code = input.getText().toString().trim();
                    if (!code.isEmpty()) {
                        prefs.edit().putString(KEY_CODE, code).apply();
                        autoEntering = false;
                        web.loadUrl(CONSOLE_URL);
                    } else {
                        askForCode(hint);
                    }
                })
                .setNegativeButton("退出", (d, w) -> finish())
                .create();
        dlg.show();
    }

    private static String quote(String s) {
        StringBuilder sb = new StringBuilder("\"");
        for (int i = 0; i < s.length(); i++) {
            char c = s.charAt(i);
            if (c == '"' || c == '\\') sb.append('\\');
            if (c < 0x20 || c > 0x7e) sb.append(String.format("\\u%04x", (int) c));
            else sb.append(c);
        }
        return sb.append('"').toString();
    }

    /** 返回键：WebView 能回退就回退，否则交系统（退出）。 */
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
        if (web != null) web.destroy();
        super.onDestroy();
    }
}
