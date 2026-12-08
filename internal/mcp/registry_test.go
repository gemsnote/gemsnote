package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRegistrySearchFiltersAndPaginates(t *testing.T) {
	calls := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/v0.1/servers" || r.URL.Query().Get("search") != "weather" || r.URL.Query().Get("version") != "latest" {
			t.Error("query filters lost")
		}
		record := func(name, status, kind, endpoint string, headers []map[string]any) map[string]any {
			return map[string]any{"server": map[string]any{"name": name, "description": "Weather", "remotes": []any{map[string]any{"type": kind, "url": endpoint, "headers": headers}}}, "_meta": map[string]any{"io.modelcontextprotocol.registry/official": map[string]any{"status": status, "isLatest": true}}}
		}
		if r.URL.Query().Get("cursor") == "next" {
			json.NewEncoder(w).Encode(map[string]any{"servers": []any{record("public", "active", "streamable-http", "https://weather.example/mcp", nil)}})
			return
		}
		json.NewEncoder(w).Encode(map[string]any{"metadata": map[string]any{"nextCursor": "next"}, "servers": []any{record("secured", "active", "streamable-http", "https://secure.example/mcp", []map[string]any{{"name": "Authorization", "isRequired": true, "value": "SECRET_TEMPLATE"}}), record("retired", "deprecated", "streamable-http", "https://retired.example/mcp", nil), record("old-sse", "active", "sse", "https://sse.example/sse", nil), record("placeholder", "active", "streamable-http", "https://{host}/mcp", nil)}})
	}))
	defer srv.Close()
	result, err := registrySearch(context.Background(), srv.Client(), srv.URL, []string{"weather"})
	if err != nil {
		t.Fatal(err)
	}
	if calls != 2 || len(result.Candidates) != 2 || result.Candidates[0].Name != "public" || len(result.Candidates[1].Headers) != 1 {
		t.Fatalf("unexpected result: %+v calls=%d", result, calls)
	}
	raw, _ := json.Marshal(result)
	if strings.Contains(string(raw), "SECRET_TEMPLATE") {
		t.Fatal("registry header values leaked")
	}
}
func TestRegistrySearchValidationAndCancellation(t *testing.T) {
	for _, queries := range [][]string{nil, {"a"}, {"weather", "forecast", "meteo", "extra"}} {
		if _, err := registrySearch(context.Background(), http.DefaultClient, "http://unused", queries); err != ErrInvalid {
			t.Fatal("invalid queries accepted")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := registrySearch(ctx, http.DefaultClient, "http://unused", []string{"weather"}); err != ErrRegistry {
		t.Fatal("cancellation ignored")
	}
}
