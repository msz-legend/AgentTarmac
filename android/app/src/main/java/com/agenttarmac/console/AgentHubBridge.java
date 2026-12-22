package com.agenttarmac.console;

import android.webkit.JavascriptInterface;

/** Web 切片依赖的固定契约；对象名 "AgentHubBridge" 与既有方法签名不可改。 */
public final class AgentHubBridge {

    interface Callbacks {
        void clearSecret();
        void requestRescan();
        void notifyApproval(String payloadJson);
        void cancelApproval(String requestId);
    }

    private final PairingStore store;
    private final Callbacks callbacks;

    AgentHubBridge(PairingStore store, Callbacks callbacks) {
        this.store = store;
        this.callbacks = callbacks;
    }

    @JavascriptInterface
    public String getPairSecret() {
        try {
            return store.secret();
        } catch (PairingStore.StoreException e) {
            return "";
        }
    }

    @JavascriptInterface
    public String getHubID() {
        return store.hubID();
    }

    @JavascriptInterface
    public void clearSecret() {
        store.clear();
        callbacks.clearSecret();
    }

    @JavascriptInterface
    public void requestRescan() {
        callbacks.requestRescan();
    }

    /** 弹出「待放行」系统通知（payload: {requestId, tool, risk, command, reason}）。 */
    @JavascriptInterface
    public void notifyApproval(String payloadJson) {
        callbacks.notifyApproval(payloadJson == null ? "" : payloadJson);
    }

    /** 权限决策落地后撤销对应通知。 */
    @JavascriptInterface
    public void cancelApproval(String requestId) {
        callbacks.cancelApproval(requestId == null ? "" : requestId);
    }
}
