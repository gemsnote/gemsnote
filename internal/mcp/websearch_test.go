package mcp

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

func TestSearchWebSources(t *testing.T) {
	fetch := func(ctx context.Context, address, key string) ([]byte, error) {
		if key != "" && !strings.HasPrefix(address, "https://api.search.brave.com/") {
			t.Error("leaked key")
		}
		switch {
		case strings.HasPrefix(address, "https://api.github.com/"):
			return []byte(`{"items":[{"full_name":"project/weather"},{"full_name":"../invalid/host"}]}`), nil
		case strings.HasPrefix(address, "https://api.search.brave.com/"):
			if key != "test" {
				t.Error("missing key")
			}
			return []byte(`{"web":{"results":[{"url":"https://docs.provider.com/reference/mcp-app"},{"url":"https://user:pass@other.org/mcp-doc"}]}}`), nil
		case address == "https://docs.provider.com/reference/mcp-app":
			return []byte(`https://other.org/mcp https://api.provider.com/v4/weather-intelligence/mcp`), nil
		case address == "https://raw.githubusercontent.com/project/weather/HEAD/README.md":
			return []byte(`{"url":"https://weather.provider.com/mcp"} https://weather.provider.com/mcp https://example.com/mcp https://your-project.fastmcp.app/mcp https://127.0.0.2/mcp https://api.provider.com/weather https://user@provider.com/mcp https://provider.com/mcp?key=abc`), nil
		default:
			t.Errorf("unexpected request %q", address)
			return nil, ErrUnavailable
		}
	}
	rows, status := searchWeb(context.Background(), []string{"weather", "forecast"}, "test", fetch)
	if status != "ok" || len(rows) != 2 || rows[0].Endpoint != "https://api.provider.com/v4/weather-intelligence/mcp" || rows[1].Document != "https://github.com/project/weather" {
		t.Fatal(status, rows)
	}
}
func TestSearchWebPartial(t *testing.T) {
	fetch := func(ctx context.Context, address, key string) ([]byte, error) {
		if strings.HasPrefix(address, "https://cn.bing.com/") {
			return []byte(`<rss><channel><item><link>https://docs.site.com/mcp-app</link></item></channel></rss>`), nil
		}
		if address == "https://docs.site.com/mcp-app" {
			return []byte("https://api.site.com/mcp"), nil
		}
		return nil, fmt.Errorf("rate limited")
	}
	leads, status := searchWeb(context.Background(), []string{"news"}, "", fetch)
	if status != "partial" || len(leads) != 1 {
		t.Fatal(status, leads)
	}
}

func TestExtractMCPRootEndpoint(t *testing.T) {
	page := webPage{"https://www.vendor.com/pages/mcp/", ""}
	rows := extractLeads(page, []byte("`https://mcp.vendor.com` https://www.vendor.com/ https://mcp.other.com"))
	if len(rows) != 1 || rows[0].Endpoint != "https://mcp.vendor.com/" {
		t.Fatal(rows)
	}
}
