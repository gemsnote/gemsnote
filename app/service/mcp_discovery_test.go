package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/gemsnote/gemsnote/internal/mcp"
	"gopkg.in/mgo.v2/bson"
)

func TestMCPDiscoveryRedisIsolation(t *testing.T) {
	const endpoint = "redis://127.0.0.1:16392/0"
	if os.Getenv("GEMSNOTE_MCP_TEST_REDIS") != endpoint {
		t.Skip("requires isolated MCP Redis on port 16392")
	}
	t.Setenv("GEMSNOTE_MAIL_REDIS_URL", endpoint)
	owner, other, id := bson.NewObjectId().Hex(), bson.NewObjectId().Hex(), bson.NewObjectId().Hex()
	limits, err := MCPDiscoverySettings()
	if err != nil {
		t.Fatal(err)
	}
	candidate := MCPDiscoveryCandidate{RegistryCandidate: mcp.RegistryCandidate{Endpoint: "https://example.test/mcp"}, ID: "candidate"}
	state := discoverySession{Candidates: []MCPDiscoveryCandidate{candidate}, Results: map[string]mcp.DiscoveryResult{"candidate": {Access: "anonymous", CandidateID: "candidate", CheckedAt: time.Now()}}, Pending: []MCPDiscoverySuggestion{{ID: "idea", Name: "Example"}}, Expires: time.Now().Add(time.Minute)}
	if err := saveDiscovery(owner, id, state, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := loadDiscovery(other, id); err != mcp.ErrNotFound {
		t.Fatalf("cross-admin result: %v", err)
	}
	if _, err := loadDiscovery(owner, bson.NewObjectId().Hex()); err != mcp.ErrNotFound {
		t.Fatalf("unknown session: %v", err)
	}
	_, unlock, err := lockDiscovery(owner, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := lockDiscovery(owner, id); err != mcp.ErrConflict {
		unlock()
		t.Fatalf("parallel lock: %v", err)
	}
	unlock()
	ctx := context.Background()
	web, err := saveWebSearch(owner, limits, state, []mcp.WebLead{
		{Name: "Existing", Endpoint: candidate.Endpoint},
		{Name: "Previously failed", Endpoint: "https://failed.example/mcp"},
		{Name: "New", Endpoint: "https://api.provider.com/mcp", Document: "https://docs.provider.com/mcp-app"},
	}, "ok", map[string]bool{"https://failed.example/mcp": true})
	if err != nil {
		t.Fatal(err)
	}
	webID := web["searchId"].(string)
	webState, err := loadDiscovery(owner, webID)
	if err != nil || !webState.Web || len(webState.Candidates) != 0 || len(webState.Pending) != 1 || webState.Pending[0].Name != "New" {
		t.Fatal("web discovery must only create new pending leads", err)
	}
	if _, err := MCPDiscoverySearch(ctx, mcp.Store{}, other, limits, MCPDiscoverySearchInput{WebFor: webID}); err != mcp.ErrNotFound {
		t.Fatalf("cross-account web lookup: %v", err)
	}
	if _, err := MCPDiscoverySearch(ctx, mcp.Store{}, owner, limits, MCPDiscoverySearchInput{WebFor: webID}); err != mcp.ErrInvalid {
		t.Fatalf("recursive web lookup: %v", err)
	}
	if _, err := MCPDiscoveryProbe(ctx, mcp.Store{}, owner, webID, []string{webState.Pending[0].ID}, limits); err != mcp.ErrInvalid {
		t.Fatalf("probed unconfirmed web endpoint: %v", err)
	}

	if _, err := MCPDiscoveryConfirm(ctx, mcp.Store{}, owner, id, "idea", "http://127.0.0.1:8080/mcp", "", "", "", "", ""); err != mcp.ErrEndpoint {
		t.Fatalf("private address confirmation: %v", err)
	}
	if _, err := MCPDiscoveryProbe(ctx, mcp.Store{}, owner, id, []string{"unknown"}, limits); err != mcp.ErrInvalid {
		t.Fatalf("unknown candidate: %v", err)
	}
	for i := 0; i < 2; i++ {
		result, err := MCPDiscoveryProbe(ctx, mcp.Store{}, owner, id, []string{"candidate"}, limits)
		if err != nil || len(result["results"].([]mcp.DiscoveryResult)) != 1 || result["progress"].(map[string]int)["checked"] != 1 {
			t.Fatalf("retry: %v %v", result, err)
		}
	}
	if _, _, err := MCPDiscoveryPreview(owner, id, "candidate"); err != mcp.ErrTestRequired {
		t.Fatalf("cache-only candidate granted preview: %v", err)
	}
}
