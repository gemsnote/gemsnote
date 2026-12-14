package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDiscoveryEndpointAndAuthEvidence(t *testing.T) {
	got, err := DiscoveryEndpoint("https://EXAMPLE.org:443/Case/%2F")
	if err != nil || got != "https://example.org/Case/%2F" {
		t.Fatalf("normalization: %q %v", got, err)
	}
	for _, address := range []string{"https://user@example.org/mcp", "https://example.org/mcp?token=x", "https://example.org/{project}"} {
		if _, err := DiscoveryEndpoint(address); err == nil {
			t.Fatalf("accepted %s", address)
		}
	}
	for _, test := range []struct {
		name, challenge, want, header string
		candidate                     RegistryCandidate
	}{
		{name: "generic bearer", challenge: "Bearer", candidate: RegistryCandidate{Headers: []string{"Authorization"}}},
		{name: "documented bearer", challenge: "Bearer", candidate: RegistryCandidate{Headers: []string{"Authorization"}, StaticBearer: true}, want: "bearer"},
		{name: "required key header", candidate: RegistryCandidate{Headers: []string{"X-API-Key"}}, want: "api_key", header: "X-API-Key"},
		{name: "conflicting key headers", candidate: RegistryCandidate{Headers: []string{"X-API-Key", "Other-Key"}}},
		{name: "reserved header", candidate: RegistryCandidate{Headers: []string{"Proxy-Authorization"}, DocumentedKey: true}},
		{name: "reviewed OAuth", challenge: "Bearer", candidate: RegistryCandidate{DeclaredOAuth: true}, want: "oauth"},
		{name: "unsafe metadata", challenge: `Bearer resource_metadata="https://different.example/auth"`, candidate: RegistryCandidate{Headers: []string{"X-API-Key"}}},
	} {
		t.Run(test.name, func(t *testing.T) {
			got, header := discoveryAuth(context.Background(), Service{Endpoint: "https://mcp.example/mcp"}, test.candidate, test.challenge)
			if got != test.want || header != test.header {
				t.Fatalf("got %q %q", got, header)
			}
		})
	}
	if got := schemaParameterNames(json.RawMessage(`{"properties":{"z":{},"a":{}}}`)); !slices.Equal(got, []string{"a", "z"}) {
		t.Fatal(got)
	}
}

func TestDiscoveryNeverUsesPrivateMCP(t *testing.T) {
	called := make(chan struct{}, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case called <- struct{}{}:
		default:
		}
		http.Error(w, "unexpected", http.StatusUnauthorized)
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	result, tools, proof := (Store{}).DiscoverCandidate(ctx, "owner", RegistryCandidate{Endpoint: server.URL + "/mcp", Name: "Private", Headers: []string{"X-API-Key"}})
	if result.Access != "" || len(tools) != 0 || proof != "" {
		t.Fatalf("private classification: %+v", result)
	}
	select {
	case <-called:
		t.Fatal("discovery contacted a private address")
	default:
	}
}

func TestDiscoveryHandshakeAuthAndPreview(t *testing.T) {
	server := sdk.NewServer(&sdk.Implementation{Name: "fixture", Version: "1"}, nil)
	server.AddTool(&sdk.Tool{Name: "search", Description: "Search news", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		t.Error("discovery invoked a business tool")
		return &sdk.CallToolResult{}, nil
	})
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Error("discovery sent credentials")
		}
		switch r.URL.Path {
		case "/key":
			http.Error(w, "API key required", http.StatusUnauthorized)
		case "/unavailable":
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		case "/forbidden":
			http.Error(w, "forbidden", http.StatusForbidden)
		default:
			handler.ServeHTTP(w, r)
		}
	}))
	defer remote.Close()
	store := Store{Keys: testKeys()}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, test := range []struct{ path, access string }{
		{"/anonymous", "anonymous"}, {"/key", "api_key"}, {"/unavailable", ""}, {"/forbidden", ""},
	} {
		t.Run(test.path, func(t *testing.T) {
			endpoint := remote.URL + test.path
			result, tools, proof := store.discoverCandidate(ctx, "admin", RegistryCandidate{Endpoint: endpoint, Name: "Fixture", Headers: []string{"X-API-Key"}}, HTTPRemote{AllowPrivate: true})
			if result.Access != test.access {
				t.Fatalf("result: %+v", result)
			}
			if test.access != "anonymous" {
				if len(tools) != 0 || proof != "" {
					t.Fatal("unverified preview was issued")
				}
				return
			}
			if len(tools) != 1 || !result.PreviewAvailable {
				t.Fatal("missing proof or tool")
			}
			input := ServiceInput{Service: Service{Endpoint: endpoint, Name: "Fixture", Auth: "none", Mode: "public"}, TestOwner: "admin", TestToken: proof}
			if _, err := store.checkedPreview(ctx, input); err != nil {
				t.Fatal(err)
			}
			input.TimeoutSeconds = 6
			if _, err := store.checkedPreview(ctx, input); err != ErrTestRequired {
				t.Fatal("changed configuration reused discovery proof")
			}
		})
	}
}

func TestMCPFakeIPRequiresTrustedHTTPSHostname(t *testing.T) {
	for _, test := range []struct {
		enabled, address string
		want             bool
	}{
		{"false", RegistryOrigin, false},
		{"true", RegistryOrigin, true},
		{"true", "https://mcp.example/mcp", true},
		{"true", "http://mcp.example/mcp", false},
		{"true", "https://198.18.1.196/mcp", false},
	} {
		t.Setenv("GEMSNOTE_MCP_ALLOW_FAKE_IP", test.enabled)
		u, err := url.Parse(test.address)
		if err != nil {
			t.Fatal(err)
		}
		if PublicPolicy(u).AllowFakeIP != test.want {
			t.Errorf("unexpected policy for %s mode %s", test.address, test.enabled)
		}
	}
}
