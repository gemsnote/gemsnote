package mcp

import (
	"context"
	"testing"
	"time"
)

func TestDiscoveryFailureCooldown(t *testing.T) {
	store, _, _, _, _ := testStore(t)
	ctx := context.Background()
	now := time.Now().UTC()
	const failed = "https://flights.example/mcp"
	const expired = "https://expired.example/mcp"
	const credentialed = "https://credentialed.example/mcp"
	save := func(endpoint string, age time.Duration, access string) {
		t.Helper()
		if err := store.SaveDiscoveryCheck(ctx, endpoint, DiscoveryResult{CheckedAt: now.Add(-age), Access: access}); err != nil {
			t.Fatal(err)
		}
	}
	save(failed, time.Hour, "")
	save(expired, 7*24*time.Hour+time.Minute, "")
	save(credentialed, time.Hour, "api_key")
	save(failed, 2*time.Hour, "anonymous") // A delayed older check must not win.
	endpoints := []string{failed, expired, credentialed, "https://unknown.example/mcp"}
	blocked, err := store.DiscoveryFailures(ctx, endpoints)
	if err != nil || len(blocked) != 1 || !blocked[failed] {
		t.Fatalf("expected only the recent failure, got %v (%v)", blocked, err)
	}
	save(failed, 0, "anonymous")
	blocked, err = store.DiscoveryFailures(ctx, endpoints)
	if err != nil || len(blocked) != 0 {
		t.Fatalf("expected latest success to clear the failure, got %v (%v)", blocked, err)
	}
}
