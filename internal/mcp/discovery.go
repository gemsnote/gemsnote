package mcp

import (
	"context"
	"encoding/json"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

type discoveryEvidenceKey struct{}

type discoveryChallenge struct {
	status int
	header string
}

type DiscoveryTool struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Parameters  []string `json:"parameters,omitempty"`
}

type DiscoveryResult struct {
	CandidateID      string          `json:"candidateId,omitempty"`
	Access           string          `json:"access,omitempty"`
	Verification     string          `json:"verification,omitempty"`
	Header           string          `json:"header,omitempty"`
	CapabilitySource string          `json:"capabilitySource,omitempty"`
	CheckedAt        time.Time       `json:"checkedAt"`
	LatencyMS        int64           `json:"latencyMs"`
	Tools            []DiscoveryTool `json:"tools,omitempty"`
	PreviewAvailable bool            `json:"previewAvailable,omitempty"`
	ToolCount        int             `json:"toolCount,omitempty"`
}

func DiscoveryEndpoint(raw string) (string, error) {
	if validateEndpoint(raw) != nil || strings.ContainsAny(raw, "{}<>") {
		return "", ErrInvalid
	}
	u, _ := url.Parse(raw)
	host := strings.ToLower(u.Hostname())
	port := u.Port()
	u.Host = host
	if port != "" && !(port == "443" && u.Scheme == "https" || port == "80" && u.Scheme == "http") {
		u.Host = net.JoinHostPort(host, port)
	} else if strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	}
	if u.Path == "" {
		u.Path = "/"
	}
	client, err := newHTTPClient(u.String(), false, nil)
	if err != nil {
		return "", err
	}
	client.CloseIdleConnections()
	return u.String(), nil
}

func (s Store) DiscoverCandidate(ctx context.Context, owner string, candidate RegistryCandidate) (DiscoveryResult, []Tool, string) {
	return s.discoverCandidate(ctx, owner, candidate, HTTPRemote{Version: s.ClientVersion})
}

func (s Store) discoverCandidate(ctx context.Context, owner string, candidate RegistryCandidate, remote HTTPRemote) (DiscoveryResult, []Tool, string) {
	start := time.Now()
	challenges := make(chan discoveryChallenge, 1)
	ctx = context.WithValue(ctx, discoveryEvidenceKey{}, challenges)
	service := Service{Endpoint: candidate.Endpoint, Name: candidate.Name, Auth: "none", Mode: "public"}
	tools, err := remote.Discover(ctx, service, "")
	result := DiscoveryResult{CheckedAt: time.Now().UTC(), LatencyMS: time.Since(start).Milliseconds()}
	if err == nil && len(tools) != 0 {
		result.Access, result.Verification, result.CapabilitySource = "anonymous", "tools_listed", "tools"
		result.ToolCount = len(tools)
		for _, tool := range tools[:min(32, len(tools))] {
			description := []rune(tool.Description)
			result.Tools = append(result.Tools, DiscoveryTool{Name: tool.Name, Description: string(description[:min(300, len(description))]), Parameters: schemaParameterNames(tool.InputSchema)})
		}
		input := ServiceInput{Service: service, TestOwner: owner}
		proof, err := s.sealPreview(input, "", tools)
		if err == nil {
			result.PreviewAvailable = true
			return result, tools, proof
		}
		return result, nil, ""
	}
	select {
	case challenge := <-challenges:
		if ctx.Err() == nil && (challenge.status == http.StatusUnauthorized || challenge.header != "") {
			result.Access, result.Header = discoveryAuth(ctx, service, candidate, challenge.header)
			if result.Access != "" {
				result.Verification, result.CapabilitySource = "auth_required", "registry"
				if result.Access == "oauth" && !candidate.DeclaredOAuth {
					result.CapabilitySource = "oauth_metadata"
				}
			}
		}
	default:
	}
	return result, nil, ""
}

func schemaParameterNames(raw json.RawMessage) []string {
	var schema struct{ Properties map[string]json.RawMessage }
	if json.Unmarshal(raw, &schema) != nil {
		return nil
	}
	names := slices.Sorted(maps.Keys(schema.Properties))
	out := make([]string, 0, min(12, len(names)))
	for _, name := range names {
		if len(name) <= 120 {
			out = append(out, name)
		}
		if len(out) == 12 {
			break
		}
	}
	return out
}

var resourceMetadata = regexp.MustCompile(`(?i)(?:^|[ ,])resource_metadata\s*=\s*"([^"]+)"`)

func discoveryAuth(ctx context.Context, service Service, candidate RegistryCandidate, challenge string) (string, string) {
	if candidate.DeclaredOAuth {
		return "oauth", ""
	}
	if metadata := resourceMetadata.FindStringSubmatch(challenge); len(metadata) == 2 {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(challenge)), "bearer ") && validResourceMetadata(ctx, service.Endpoint, metadata[1]) {
			return "oauth", ""
		}
		return "", ""
	}
	if len(candidate.Headers) != 1 {
		return "", ""
	}
	header := candidate.Headers[0]
	if strings.EqualFold(header, "Authorization") {
		if candidate.DocumentedBearer || candidate.StaticBearer && strings.HasPrefix(strings.ToLower(strings.TrimSpace(challenge)), "bearer") {
			return "bearer", ""
		}
		return "", ""
	}
	name := strings.ToLower(header)
	if (candidate.DocumentedKey || strings.Contains(name, "key") || strings.Contains(name, "token")) && DiscoveryKeyHeader(header) {
		return "api_key", header
	}
	return "", ""
}

func DiscoveryKeyHeader(header string) bool {
	return validateService(ServiceInput{Service: Service{Name: "MCP", Mode: "public", Auth: "header", Header: header}}) == nil
}

func validResourceMetadata(ctx context.Context, endpoint, metadata string) bool {
	if validateEndpoint(metadata) != nil {
		return false
	}
	resource, _ := url.Parse(endpoint)
	target, _ := url.Parse(metadata)
	if target.Scheme != "https" || resource.Scheme != target.Scheme || !strings.EqualFold(resource.Host, target.Host) {
		return false
	}
	client, err := newHTTPClient(metadata, false, nil)
	if err != nil {
		return false
	}
	defer client.CloseIdleConnections()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, metadata, nil)
	if err != nil {
		return false
	}
	res, err := client.Do(req)
	if err != nil {
		return false
	}
	defer res.Body.Close()
	var document struct {
		Resource string   `json:"resource"`
		Servers  []string `json:"authorization_servers"`
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, 32769))
	if err != nil || len(body) > 32768 || res.StatusCode != http.StatusOK || json.Unmarshal(body, &document) != nil || document.Resource != endpoint || len(document.Servers) == 0 {
		return false
	}
	for _, issuer := range document.Servers {
		if strings.HasPrefix(issuer, "https://") && validateEndpoint(issuer) == nil {
			return true
		}
	}
	return false
}
