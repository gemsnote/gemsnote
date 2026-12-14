package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"
)

const RegistryOrigin = "https://registry.modelcontextprotocol.io"

var ErrRegistry = errors.New("mcpRegistryUnavailable")

type RegistryCandidate struct {
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	Endpoint         string   `json:"endpoint"`
	Source           string   `json:"source"`
	Headers          []string `json:"requiredHeaders"`
	StaticBearer     bool     `json:"staticBearer,omitempty"`
	OfficialURL      string   `json:"officialUrl,omitempty"`
	DocumentedKey    bool     `json:"-"`
	DocumentedBearer bool     `json:"-"`
	DeclaredOAuth    bool     `json:"-"`
}
type RegistryResult struct {
	Candidates []RegistryCandidate `json:"candidates"`
	Truncated  bool                `json:"truncated"`
}

// RegistrySearch uses a fixed public directory, never a model-provided URL.
// Metadata is untrusted and does not grant tool approval or prove anonymous access.
func RegistrySearch(ctx context.Context, queries []string) (RegistryResult, error) {
	client, err := newHTTPClient(RegistryOrigin, false, nil)
	if err != nil {
		return RegistryResult{}, ErrRegistry
	}
	defer client.CloseIdleConnections()
	client.Timeout = 20 * time.Second
	return registrySearch(ctx, client, RegistryOrigin, queries)
}
func registrySearch(ctx context.Context, client *http.Client, origin string, queries []string) (RegistryResult, error) {
	out := RegistryResult{Candidates: []RegistryCandidate{}}
	if len(queries) == 0 || len(queries) > 3 {
		return out, ErrInvalid
	}
	for _, q := range queries {
		n := utf8.RuneCountInString(strings.TrimSpace(q))
		if n < 3 || n > 80 {
			return out, ErrInvalid
		}
	}
	seen := map[string]bool{}
	for _, query := range queries {
		cursor := ""
		for page := 0; page < 3; page++ {
			values := url.Values{"search": {strings.TrimSpace(query)}, "version": {"latest"}, "limit": {"100"}}
			if cursor != "" {
				values.Set("cursor", cursor)
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, origin+"/v0.1/servers?"+values.Encode(), nil)
			if err != nil {
				return out, ErrRegistry
			}
			req.Header.Set("Accept", "application/json")
			resp, err := client.Do(req)
			if err != nil {
				return out, ErrRegistry
			}
			raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
			resp.Body.Close()
			if resp.StatusCode != 200 || readErr != nil || len(raw) > 2*1024*1024 {
				return out, ErrRegistry
			}
			var body struct {
				Servers []struct {
					Server struct {
						Name        string
						WebsiteURL  string
						Description string
						Remotes     []struct {
							Type    string
							URL     string
							Headers []struct {
								Name        string
								IsRequired  bool
								Description string
								Value       string
							}
						}
					}
					Meta map[string]struct {
						Status   string
						IsLatest bool
					} `json:"_meta"`
				}
				Metadata struct{ NextCursor string }
			}
			if json.Unmarshal(raw, &body) != nil || body.Servers == nil {
				return out, ErrRegistry
			}
			for _, entry := range body.Servers {
				meta := entry.Meta["io.modelcontextprotocol.registry/official"]
				if meta.Status != "active" || !meta.IsLatest {
					continue
				}
				for _, remote := range entry.Server.Remotes {
					if remote.Type != "streamable-http" || validateEndpoint(remote.URL) != nil || strings.ContainsAny(remote.URL, "{}<>") {
						continue
					}
					if seen[remote.URL] {
						continue
					}
					seen[remote.URL] = true
					headers := []string{}
					staticBearer := false
					for _, h := range remote.Headers {
						if h.IsRequired {
							headers = append(headers, h.Name)
							d := strings.ToLower(h.Description)
							if strings.EqualFold(h.Name, "Authorization") && !strings.Contains(d, "oauth") && (strings.Contains(d, "api key") || strings.Contains(d, "static token") || strings.Contains(d, "personal access token") || strings.Contains(strings.ToLower(h.Value), "{api_key}")) {
								staticBearer = true
							}
						}
					}
					name := entry.Server.Name
					description := entry.Server.Description
					if utf8.RuneCountInString(name) > 120 || len(description) > 4000 {
						continue
					}
					out.Candidates = append(out.Candidates, RegistryCandidate{Name: name, Description: description, Endpoint: remote.URL, Headers: headers, StaticBearer: staticBearer, OfficialURL: entry.Server.WebsiteURL, Source: fmt.Sprintf("%s/v0.1/servers/%s/versions/latest", RegistryOrigin, url.PathEscape(name))})
				}
			}
			cursor = body.Metadata.NextCursor
			if cursor == "" {
				break
			}
			if page == 2 {
				out.Truncated = true
			}
		}
	}
	// Bound model input while keeping records with fewer declared required headers first.
	// Missing header metadata is not a guarantee of no authentication.
	for i := 1; i < len(out.Candidates); i++ {
		for j := i; j > 0 && len(out.Candidates[j].Headers) < len(out.Candidates[j-1].Headers); j-- {
			out.Candidates[j], out.Candidates[j-1] = out.Candidates[j-1], out.Candidates[j]
		}
	}
	if len(out.Candidates) > 40 {
		out.Candidates = out.Candidates[:40]
		out.Truncated = true
	}
	return out, nil
}
