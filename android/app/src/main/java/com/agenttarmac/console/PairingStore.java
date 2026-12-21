package com.agenttarmac.console;

import android.content.Context;
import android.content.SharedPreferences;
import android.security.keystore.KeyGenParameterSpec;
import android.security.keystore.KeyProperties;
import android.util.Base64;
import android.util.Log;

import java.io.IOException;
import java.nio.charset.StandardCharsets;
import java.security.GeneralSecurityException;
import java.security.InvalidAlgorithmParameterException;
import java.security.InvalidKeyException;
import java.security.KeyStore;
import java.security.KeyStoreException;
import java.security.NoSuchAlgorithmException;
import java.security.UnrecoverableEntryException;
import java.util.Arrays;

import javax.crypto.Cipher;
import javax.crypto.KeyGenerator;
import javax.crypto.SecretKey;
import javax.crypto.spec.GCMParameterSpec;

/** 绑定信息持久化：secret 用 Android Keystore 中的 AES-GCM 密钥加密后落私有 prefs。 */
final class PairingStore {

    private static final String PREFS = "agenthub_pairing";
    private static final String KEY_ALIAS = "agenthub_pairing_secret_v2";
    private static final String KEY_HUB_ID = "hub_id";
    private static final String KEY_RELAY = "relay_entry";
    private static final String KEY_DIRECT = "direct_entry";
    private static final String KEY_SECRET = "secret_ciphertext";
    private static final String KEY_IV = "secret_iv";

    private static final String ANDROID_KEYSTORE = "AndroidKeyStore";
    private static final String AES_GCM = "AES/GCM/NoPadding";
    private static final int GCM_TAG_BITS = 128;
    private static final int GCM_IV_BYTES = 12;

    private final SharedPreferences prefs;

    PairingStore(Context context) {
        prefs = context.getApplicationContext().getSharedPreferences(PREFS, Context.MODE_PRIVATE);
    }

    static final class Pairing {
        final String hubID;
        final String relay;
        final String direct;
        final String secret;

        Pairing(String hubID, String relay, String direct, String secret) {
            this.hubID = hubID;
            this.relay = relay;
            this.direct = direct;
            this.secret = secret;
        }
    }

    static final class StoreException extends Exception {
        StoreException(String message, Throwable cause) {
            super(message, cause);
        }
    }

    /** 无绑定返回 null；密文损坏/密钥缺失时抛 StoreException，由调用方展示错误。 */
    Pairing load() throws StoreException {
        String hubID = prefs.getString(KEY_HUB_ID, "");
        String relay = prefs.getString(KEY_RELAY, "");
        String direct = prefs.getString(KEY_DIRECT, "");
        String encoded = prefs.getString(KEY_SECRET, "");
        String iv = prefs.getString(KEY_IV, "");
        if (hubID.isEmpty() && encoded.isEmpty() && relay.isEmpty() && direct.isEmpty()) {
            return null;
        }
        if (hubID.isEmpty() || encoded.isEmpty() || iv.isEmpty()) {
            throw new StoreException("绑定信息不完整，请重新扫码", null);
        }
        String secret = decrypt(encoded, iv);
        return new Pairing(hubID, relay, direct, secret);
    }

    String secret() throws StoreException {
        String encoded = prefs.getString(KEY_SECRET, "");
        String iv = prefs.getString(KEY_IV, "");
        if (encoded.isEmpty() || iv.isEmpty()) {
            return "";
        }
        return decrypt(encoded, iv);
    }

    String hubID() {
        return prefs.getString(KEY_HUB_ID, "");
    }

    void save(Pairing pairing) throws StoreException {
        byte[] iv = new byte[GCM_IV_BYTES];
        new java.security.SecureRandom().nextBytes(iv);
        String encoded;
        try {
            Cipher cipher = Cipher.getInstance(AES_GCM);
            cipher.init(Cipher.ENCRYPT_MODE, loadOrCreateKey(), new GCMParameterSpec(GCM_TAG_BITS, iv));
            byte[] ciphertext = cipher.doFinal(pairing.secret.getBytes(StandardCharsets.UTF_8));
            encoded = Base64.encodeToString(ciphertext, Base64.NO_WRAP);
        } catch (GeneralSecurityException e) {
            Log.e("PairingStore", "encrypt failed", e);
            throw new StoreException("加密 pairing secret 失败", e);
        }
        prefs.edit()
                .putString(KEY_HUB_ID, pairing.hubID)
                .putString(KEY_RELAY, pairing.relay)
                .putString(KEY_DIRECT, pairing.direct)
                .putString(KEY_SECRET, encoded)
                .putString(KEY_IV, Base64.encodeToString(iv, Base64.NO_WRAP))
                .apply();
    }

    void clear() {
        prefs.edit().clear().apply();
    }

    private String decrypt(String encoded, String ivText) throws StoreException {
        try {
            byte[] iv = Base64.decode(ivText, Base64.NO_WRAP);
            if (iv.length != GCM_IV_BYTES) {
                throw new StoreException("绑定信息已损坏，请重新扫码", null);
            }
            SecretKey key = loadKey();
            if (key == null) {
                throw new StoreException("Keystore 密钥缺失，请重新扫码", null);
            }
            Cipher cipher = Cipher.getInstance(AES_GCM);
            cipher.init(Cipher.DECRYPT_MODE, key, new GCMParameterSpec(GCM_TAG_BITS, iv));
            byte[] plain = cipher.doFinal(Base64.decode(encoded, Base64.NO_WRAP));
            String secret = new String(plain, StandardCharsets.UTF_8);
            Arrays.fill(plain, (byte) 0);
            if (secret.isEmpty()) {
                throw new StoreException("绑定 secret 为空，请重新扫码", null);
            }
            return secret;
        } catch (GeneralSecurityException | IllegalArgumentException e) {
            throw new StoreException("解密 pairing secret 失败，请重新扫码", e);
        }
    }

    private SecretKey loadKey() throws StoreException {
        try {
            KeyStore ks = KeyStore.getInstance(ANDROID_KEYSTORE);
            ks.load(null);
            KeyStore.Entry entry = ks.getEntry(KEY_ALIAS, null);
            if (entry instanceof KeyStore.SecretKeyEntry) {
                return ((KeyStore.SecretKeyEntry) entry).getSecretKey();
            }
            return null;
        } catch (GeneralSecurityException | IOException e) {
            throw new StoreException("读取 Keystore 失败", e);
        }
    }

    private SecretKey loadOrCreateKey() throws StoreException {
        SecretKey existing = loadKey();
        if (existing != null) {
            return existing;
        }
        try {
            KeyGenParameterSpec spec = new KeyGenParameterSpec.Builder(
                    KEY_ALIAS,
                    KeyProperties.PURPOSE_ENCRYPT | KeyProperties.PURPOSE_DECRYPT)
                    .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                    .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                    // Allow caller-supplied IV in ENCRYPT_MODE (we generate a fresh
                    // 12-byte IV per save); default Keystore policy forbids it.
                    .setRandomizedEncryptionRequired(false)
                    .setKeySize(256)
                    .build();
            KeyGenerator generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, ANDROID_KEYSTORE);
            generator.init(spec);
            return generator.generateKey();
        } catch (GeneralSecurityException e) {
            throw new StoreException("生成 Keystore 密钥失败", e);
        }
    }
}
