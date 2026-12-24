package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
)

func getBody(t *testing.T, url string, header map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodGet, url, nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET %s: %v", url, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, string(raw)
}

// #1: the console ships as three files and the two assets are served with an
// ETag so an upgrade revalidates instead of running stale JS.
func TestConsoleAssetsServed(t *testing.T) {
	ts, _, _ := newTestDaemon(t)

	resp, body := getBody(t, ts.URL+"/console.css", nil)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "text/css") {
		t.Fatalf("console.css = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(body, ":root{") {
		t.Fatal("console.css does not look like the console stylesheet")
	}

	resp, body = getBody(t, ts.URL+"/console.js", nil)
	if resp.StatusCode != 200 || !strings.Contains(resp.Header.Get("Content-Type"), "text/javascript") {
		t.Fatalf("console.js = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(body, `"use strict"`) {
		t.Fatal("console.js does not look like the console script")
	}
	etag := resp.Header.Get("ETag")
	if etag == "" {
		t.Fatal("console.js has no ETag")
	}
	resp, _ = getBody(t, ts.URL+"/console.js", map[string]string{"If-None-Match": etag})
	if resp.StatusCode != http.StatusNotModified {
		t.Fatalf("revalidation = %d, want 304", resp.StatusCode)
	}

	// The markup points at the split assets instead of inlining them.
	resp, html := getBody(t, ts.URL+"/", nil)
	if resp.StatusCode != 200 {
		t.Fatalf("GET / = %d", resp.StatusCode)
	}
	if !strings.Contains(html, `href="console.css"`) || !strings.Contains(html, `src="console.js"`) {
		t.Fatal("index.html does not reference the split assets")
	}
	if strings.Contains(html, "<style>") {
		t.Fatal("index.html still inlines the stylesheet")
	}
}

// The brand mark (Merge Gate logo) is referenced with a relative URL: under the
// relay the console is served at /<hubID>/, so a root-absolute /favicon.ico
// would be requested from the relay origin and fail with an offline-hub 502
// (seen on the Android WebView, which then rendered a broken <img>).
func TestBrandMarkSurvivesRelayPrefix(t *testing.T) {
	ts, _, _ := newTestDaemon(t)

	resp, body := getBody(t, ts.URL+"/favicon.ico", nil)
	if resp.StatusCode != http.StatusOK || !strings.Contains(resp.Header.Get("Content-Type"), "image/svg+xml") {
		t.Fatalf("favicon.ico = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	if !strings.Contains(body, "汇流过闸") || strings.Contains(body, ">A</text>") {
		t.Fatal("favicon.ico does not serve the Merge Gate brand mark")
	}
	if resp.Header.Get("Cache-Control") == "" {
		t.Fatal("favicon.ico has no Cache-Control")
	}

	resp, html := getBody(t, ts.URL+"/", nil)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / = %d", resp.StatusCode)
	}
	if !strings.Contains(html, `href="favicon.ico"`) || !strings.Contains(html, `src="favicon.ico"`) {
		t.Fatal("brand mark refs must stay relative so relay /<hubID>/ serves them")
	}
	if strings.Contains(html, `"/favicon.ico"`) {
		t.Fatal("index.html still references the brand mark with a root-absolute path")
	}
}

// #1 hot update: in dev mode the sources are read from disk on every request
// and the asset hash the page polls changes as soon as a file is edited.
func TestDevConsoleHotUpdate(t *testing.T) {
	db, err := acpclient.InitDB(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	srv := NewServer("127.0.0.1:0", NewBridge(nil), acpclient.NewStore(db), testToken, nil)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	// Outside dev mode the hot-update endpoint does not exist.
	if resp, _ := getBody(t, ts.URL+"/api/dev/assets", nil); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("dev assets without dev mode = %d, want 404", resp.StatusCode)
	}

	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", name, err)
		}
	}
	write("index.html", "<!doctype html><script>window.__TARMAC_BOOT__=/*__BOOT__*/null;</script>")
	write("console.css", "/* edited stylesheet */")
	write("console.js", "/* edited script */")
	srv.SetDevMode(true)
	srv.SetDevWebDir(dir)

	resp, body := getBody(t, ts.URL+"/console.css", nil)
	if resp.StatusCode != 200 || body != "/* edited stylesheet */" {
		t.Fatalf("dev console.css = %d %q", resp.StatusCode, body)
	}
	if cc := resp.Header.Get("Cache-Control"); cc != "no-store" {
		t.Fatalf("dev Cache-Control = %q, want no-store", cc)
	}
	_, html := getBody(t, ts.URL+"/", nil)
	if !strings.Contains(html, `"dev":true`) {
		t.Fatal("dev BOOT does not flag dev mode")
	}

	hash := func() string {
		_, raw := getBody(t, ts.URL+"/api/dev/assets", nil)
		var m map[string]any
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			t.Fatalf("dev assets json: %v (%q)", err, raw)
		}
		return m["hash"].(string)
	}
	before := hash()
	write("console.js", "/* edited script v2 */")
	if after := hash(); after == before {
		t.Fatal("dev asset hash did not change after an edit")
	}
	if _, body := getBody(t, ts.URL+"/console.js", nil); body != "/* edited script v2 */" {
		t.Fatalf("edited console.js served as %q", body)
	}
}
