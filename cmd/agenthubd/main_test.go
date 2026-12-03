package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/zalando/go-keyring"
)

// uniqueKeyringService keeps the test away from the real "AgentHub" entry, so
// exercising the migration can never overwrite a user's production token.
func uniqueKeyringService(t *testing.T) string {
	t.Helper()
	service := fmt.Sprintf("AgentHub-test-%d-%d", os.Getpid(), time.Now().UnixNano())
	t.Cleanup(func() { _ = keyring.Delete(service, "api-token") })
	return service
}

func requireKeyring(t *testing.T, service string) {
	t.Helper()
	if err := keyring.Set(service, "api-token", strings.Repeat("probe", 8)); err != nil {
		t.Skipf("OS keyring unavailable: %v", err)
	}
	if err := keyring.Delete(service, "api-token"); err != nil {
		t.Skipf("OS keyring delete unavailable: %v", err)
	}
}

func TestResolveTokenMigratesLegacyFileToKeyring(t *testing.T) {
	service := uniqueKeyringService(t)
	requireKeyring(t, service)
	t.Setenv("AGENTHUB_KEYRING_SERVICE", service)
	t.Setenv("AGENTHUB_TOKEN", "")

	dir := t.TempDir()
	legacy := strings.Repeat("a", 64)
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte(legacy+"\n"), 0o600); err != nil {
		t.Fatalf("write legacy token: %v", err)
	}

	got, err := resolveToken("", dir, false)
	if err != nil {
		t.Fatalf("resolveToken: %v", err)
	}
	if got != legacy {
		t.Fatalf("token = %q, want legacy token", got)
	}
	if _, err := os.Stat(tokenPath); !os.IsNotExist(err) {
		t.Fatalf("legacy token file still present after migration (stat err=%v)", err)
	}
	stored, err := keyring.Get(service, "api-token")
	if err != nil {
		t.Fatalf("read migrated keyring entry: %v", err)
	}
	if stored != legacy {
		t.Fatalf("keyring token = %q, want legacy token", stored)
	}

	// A later start with no token file must reuse the keyring entry, not mint
	// a fresh token.
	again, err := resolveToken("", dir, false)
	if err != nil {
		t.Fatalf("second resolveToken: %v", err)
	}
	if again != legacy {
		t.Fatalf("second resolveToken = %q, want keyring token", again)
	}
}

func TestResolveTokenKeepsLegacyFileWhenRequested(t *testing.T) {
	service := uniqueKeyringService(t)
	requireKeyring(t, service)
	t.Setenv("AGENTHUB_KEYRING_SERVICE", service)
	t.Setenv("AGENTHUB_TOKEN", "")

	dir := t.TempDir()
	legacy := strings.Repeat("b", 64)
	tokenPath := filepath.Join(dir, "token")
	if err := os.WriteFile(tokenPath, []byte(legacy), 0o600); err != nil {
		t.Fatalf("write legacy token: %v", err)
	}

	got, err := resolveToken("", dir, true)
	if err != nil {
		t.Fatalf("resolveToken: %v", err)
	}
	if got != legacy {
		t.Fatalf("token = %q, want legacy token", got)
	}
	raw, err := os.ReadFile(tokenPath)
	if err != nil {
		t.Fatalf("legacy token file was not re-created: %v", err)
	}
	if string(trimSpaceBytes(raw)) != legacy {
		t.Fatalf("legacy token file content mismatch")
	}
}
