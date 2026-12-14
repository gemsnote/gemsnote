package mcp

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/publicsuffix"
)

type WebLead struct{ Name, Endpoint, Document string }
type webPage struct{ link, readme string }
type webFetcher func(context.Context, string, string) ([]byte, error)

var webSlots = make(chan struct{}, 2)
var webWords = regexp.MustCompile(`[\pL\pN]+(?:[-.][\pL\pN]+)*`)
var githubBranch = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)
var githubRepo = regexp.MustCompile(`^[A-Za-z0-9_-]+/[A-Za-z0-9_.-]+$`)
var webURL = regexp.MustCompile("https://[^\\s\x22\x27\x60<>\\\\]+")
var placeholder = regexp.MustCompile(`(?i)(^|[.-])(your|placeholder|localhost|example)([.-]|$)`)
var mcpRoute = regexp.MustCompile(`(?i)^/(?:[a-z0-9_.-]+/)*mcp(?:-server)?/?$`)

// Requests are isolated per origin, with no redirects, cookies or ambient proxies.
func fetchWeb(ctx context.Context, address, key string) ([]byte, error) {
	u, err := url.Parse(address)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return nil, ErrEndpoint
	}
	client, err := newHTTPClient("https://"+u.Host, false, nil)
	if err != nil {
		return nil, err
	}
	defer client.CloseIdleConnections()
	client.Timeout = 8 * time.Second
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "GemsNote-MCP-Discovery/1.0")
	if key != "" && u.Host == "api.search.brave.com" {
		req.Header.Set("X-Subscription-Token", key)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, ErrUnavailable
	}
	const size = 2 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, size+1))
	if len(b) > size {
		return nil, ErrLimit
	}
	return b, err
}

func searchPages(ctx context.Context, fetch webFetcher, topic, key string, github bool) ([]webPage, error) {
	var pages []webPage
	if github {
		b, err := fetch(ctx, "https://api.github.com/search/repositories?per_page=10&q="+url.QueryEscape(topic+" mcp in:name,description"), "")
		if err != nil {
			return nil, err
		}
		var res struct {
			Items []struct {
				Repo   string `json:"full_name"`
				Branch string `json:"default_branch"`
			}
		}
		if json.Unmarshal(b, &res) != nil || res.Items == nil {
			return nil, ErrUnavailable
		}
		for _, r := range res.Items {
			if githubRepo.MatchString(r.Repo) {
				branch := r.Branch
				if !githubBranch.MatchString(branch) {
					branch = "HEAD"
				}
				pages = append(pages, webPage{"https://github.com/" + r.Repo, "https://raw.githubusercontent.com/" + r.Repo + "/" + branch + "/README.md"})
			}
		}
		return pages, nil
	}
	query := url.QueryEscape(topic + " MCP app hosted URL remote server free MCP")
	var links []string
	if key != "" {
		b, err := fetch(ctx, "https://api.search.brave.com/res/v1/web/search?count=10&q="+query, key)
		if err != nil {
			return nil, err
		}
		var res struct {
			Web struct{ Results []struct{ URL string } }
		}
		if json.Unmarshal(b, &res) != nil || res.Web.Results == nil {
			return nil, ErrUnavailable
		}
		for _, v := range res.Web.Results {
			links = append(links, v.URL)
		}
	} else {
		b, err := fetch(ctx, "https://cn.bing.com/search?format=rss&q="+query, "")
		if err != nil {
			return nil, err
		}
		var res struct {
			XMLName xml.Name `xml:"rss"`
			Links   []string `xml:"channel>item>link"`
		}
		if xml.Unmarshal(b, &res) != nil {
			return nil, ErrUnavailable
		}
		links = res.Links
	}
	for _, link := range links {
		u, err := url.Parse(link)
		if err != nil || u.Scheme != "https" || u.Port() != "" || u.User != nil || u.RawQuery != "" || len(link) > 1024 {
			continue
		}
		u.Fragment = ""
		if u.Host == "github.com" {
			repo := strings.Trim(u.Path, "/")
			if githubRepo.MatchString(repo) {
				pages = append(pages, webPage{u.String(), "https://raw.githubusercontent.com/" + repo + "/HEAD/README.md"})
			}
		} else if strings.Contains(strings.ToLower(u.Host+u.Path), "mcp") && !mcpRoute.MatchString(u.Path) {
			if _, err := publicsuffix.EffectiveTLDPlusOne(u.Host); err == nil {
				pages = append(pages, webPage{u.String(), ""})
			}
		}
	}
	return pages, nil
}

// A dedicated MCP hostname can serve Streamable HTTP at its root.
func documentedMCPRoute(endpoint *url.URL) bool {
	if mcpRoute.MatchString(endpoint.Path) {
		return true
	}
	host := strings.ToLower(endpoint.Hostname())
	return strings.HasPrefix(host, "mcp.") && (endpoint.Path == "" || endpoint.Path == "/")
}

func extractLeads(page webPage, body []byte) []WebLead {
	var leads []WebLead
	doc, _ := url.Parse(page.link)
	domain, _ := publicsuffix.EffectiveTLDPlusOne(doc.Hostname())
	for _, match := range webURL.FindAllString(html.UnescapeString(string(body)), 512) {
		raw := strings.TrimRight(match, ".,;:)]*")
		u, err := url.Parse(raw)
		if err != nil || u.User != nil || u.Port() != "" || !documentedMCPRoute(u) || strings.Contains(u.Path, "..") {
			continue
		}
		site, err := publicsuffix.EffectiveTLDPlusOne(u.Hostname())
		if err != nil || net.ParseIP(u.Hostname()) != nil || placeholder.MatchString(u.Hostname()) || site == "github.com" || strings.HasPrefix(u.Path, "/docs/") {
			continue
		}
		if page.readme == "" && domain != site {
			continue
		}
		endpoint, err := DiscoveryEndpoint(raw)
		if err != nil {
			continue
		}
		name := u.Hostname()
		if page.readme != "" && mcpRoute.MatchString(u.Path) {
			name = strings.Trim(doc.Path, "/")
		}
		leads = append(leads, WebLead{name, endpoint, page.link})
	}
	return leads
}

// WebSearch returns unverified leads only. No extracted endpoint is contacted here.
func WebSearch(ctx context.Context, queries []string, key string) ([]WebLead, string) {
	select {
	case webSlots <- struct{}{}:
		defer func() { <-webSlots }()
	default:
		return nil, "busy"
	}
	ctx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()
	return searchWeb(ctx, queries, key, fetchWeb)
}

func searchWeb(ctx context.Context, queries []string, key string, fetch webFetcher) ([]WebLead, string) {
	var terms []string
	seen := map[string]bool{"mcp": true}
	for _, q := range queries {
		for _, word := range webWords.FindAllString(strings.ToLower(q), 3) {
			if !seen[word] && len(word) <= 48 {
				terms = append(terms, word)
				seen[word] = true
			}
		}
		if len(terms) >= 2 {
			break
		}
	}
	if len(terms) == 0 {
		return nil, "empty"
	}
	topic := strings.Join(terms[:min(len(terms), 3)], " ")
	primary := strings.SplitN(terms[0], ".", 2)[0]
	topics := [...]string{topic, primary, primary + ` "streamable http"`, topic + " remote"}
	if primary == topic {
		topics[3] = topic + " hosted"
	}
	var lists [len(topics)][]webPage
	var errs [len(topics)]error
	var wg sync.WaitGroup
	for i := range lists {
		wg.Go(func() { lists[i], errs[i] = searchPages(ctx, fetch, topics[i], key, i != 0) })
	}
	wg.Wait()
	status := "ok"
	failed := 0
	for _, err := range errs {
		if err != nil {
			failed++
		}
	}
	if failed == len(errs) {
		return nil, "unavailable"
	}
	if failed > 0 {
		status = "partial"
	}
	var pages []webPage
	for i := 0; i < 10 && len(pages) < 10; i++ {
		for _, list := range lists {
			if i < len(list) && !seen[list[i].link] && len(pages) < 10 {
				seen[list[i].link] = true
				pages = append(pages, list[i])
			}
		}
	}
	results := make([][]WebLead, len(pages))
	failures := make([]bool, len(pages))
	slots := make(chan struct{}, 5)
	for i, p := range pages {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			addr := p.readme
			if addr == "" {
				addr = p.link
			}
			data, err := fetch(ctx, addr, "")
			if err != nil {
				failures[i] = true
				return
			}
			results[i] = extractLeads(p, data)
		})
	}
	wg.Wait()
	var out []WebLead
	for i, rows := range results {
		if failures[i] {
			status = "partial"
		}
		for _, r := range rows {
			if !seen[r.Endpoint] && len(out) < 8 {
				out = append(out, r)
				seen[r.Endpoint] = true
			}
		}
	}
	return out, status
}
