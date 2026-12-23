package server

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
)

// #7: the OpenAPI document must stay in sync with the real route table and be
// served to clients. It is generated from server.go, and this test re-derives
// the routes from the source to catch drift.
func TestOpenAPICoversEveryRoute(t *testing.T) {
	raw, err := fs.ReadFile(webFS, "web/openapi.json")
	if err != nil {
		t.Fatalf("read openapi.json: %v", err)
	}
	var doc struct {
		OpenAPI string `json:"openapi"`
		Paths   map[string]map[string]struct {
			OperationID string   `json:"operationId"`
			Summary     string   `json:"summary"`
			Tags        []string `json:"tags"`
			Responses   map[string]any `json:"responses"`
		} `json:"paths"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("openapi.json is not valid JSON: %v", err)
	}
	if doc.OpenAPI == "" || doc.OpenAPI[:2] != "3." {
		t.Fatalf("openapi version = %q", doc.OpenAPI)
	}

	// Re-derive the routes from server.go (same package directory at test time).
	src, err := os.ReadFile("server.go")
	if err != nil {
		t.Fatalf("read server.go: %v", err)
	}
	routeRE := regexp.MustCompile(`mux\.HandleFunc\("([A-Z]+) ([^"]+)"`)
	seen := 0
	for _, m := range routeRE.FindAllStringSubmatch(string(src), -1) {
		method, path := m[1], m[2]
		if path == "/{$}" {
			path = "/"
		}
		op, ok := doc.Paths[path][strings.ToLower(method)]
		if !ok {
			t.Errorf("%s %s missing from openapi.json", method, path)
			continue
		}
		seen++
		if op.OperationID == "" || op.Summary == "" || len(op.Tags) == 0 {
			t.Errorf("%s %s: incomplete operation %+v", method, path, op)
		}
		if _, ok := op.Responses["200"]; !ok {
			t.Errorf("%s %s: no 200 response", method, path)
		}
	}
	if seen == 0 {
		t.Fatal("no routes matched in server.go")
	}

	// Served to clients with JSON content type.
	ts, _, _ := newTestDaemon(t)
	resp, err := http.Get(ts.URL + "/openapi.json")
	if err != nil {
		t.Fatalf("GET openapi.json: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("openapi.json = %d %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
}
