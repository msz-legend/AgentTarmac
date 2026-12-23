package server

import (
	"net/http/httptest"
	"testing"

	"github.com/agenttarmac/agenttarmac/internal/acpclient"
)

// #17: once a pairing store is bound, agent attributions carry the real hub
// identity (the stable hubID) instead of the literal "hub".
func TestInstanceIdentityIsHubID(t *testing.T) {
	db, err := acpclient.InitDB(t.TempDir() + "/test.db")
	if err != nil {
		t.Fatalf("InitDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	store := acpclient.NewStore(db)
	bridge := NewBridge(nil)
	srv := NewServer("127.0.0.1:0", bridge, store, testToken, nil)
	// The identity is process-wide; restore the default for other tests.
	t.Cleanup(func() { SetInstanceID("hub") })
	srv.SetPairingStore(t.TempDir())

	hub := srv.HubID()
	if hub == "" {
		t.Fatal("HubID empty after SetPairingStore")
	}
	if got := InstanceID(); got != hub {
		t.Fatalf("InstanceID() = %q, want hubID %q", got, hub)
	}
	if ref := agentRef("claude_code"); ref == nil || ref.InstanceID != hub {
		t.Fatalf("agentRef instance = %+v, want %q", ref, hub)
	}

	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	_, agents := getJSON(t, ts.URL+"/api/agents", testToken)
	for _, raw := range agents["agents"].([]any) {
		if a := raw.(map[string]any); a["instance_id"] != hub {
			t.Fatalf("agents instance_id = %v, want %q", a["instance_id"], hub)
		}
	}
}
