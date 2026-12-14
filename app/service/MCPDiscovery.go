package service

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/garyburd/redigo/redis"

	"github.com/gemsnote/gemsnote/internal/mcp"
	"github.com/gemsnote/gemsnote/internal/runtimeconfig"
	"github.com/revel/revel"
	"gopkg.in/mgo.v2/bson"
)

type MCPDiscoveryLimits struct {
	MaxCandidates int `json:"maxCandidates"`
	MaxProbes     int `json:"maxProbes"`
	Concurrency   int `json:"concurrency"`
	MaxResults    int `json:"maxResults"`
	TimeoutMS     int `json:"timeoutMs"`
	total, cache  time.Duration
}

func MCPDiscoverySettings() (MCPDiscoveryLimits, error) {
	l := MCPDiscoveryLimits{MaxCandidates: 40, MaxProbes: 16, Concurrency: 5, MaxResults: 10, TimeoutMS: 6000, total: 20 * time.Second, cache: time.Hour}
	if c := revel.Config; c != nil {
		if !c.BoolDefault("mcp.discovery.enabled", true) {
			return l, mcp.ErrUnavailable
		}
		l.MaxCandidates = c.IntDefault("mcp.discovery.max_candidates", 40)
		l.MaxProbes = c.IntDefault("mcp.discovery.max_probes", 16)
		l.Concurrency = c.IntDefault("mcp.discovery.concurrency", 5)
		l.MaxResults = c.IntDefault("mcp.discovery.max_results", 10)
		l.TimeoutMS = c.IntDefault("mcp.discovery.timeout", 6) * 1000
		l.total = time.Duration(c.IntDefault("mcp.discovery.total_timeout", 20)) * time.Second
		l.cache = time.Duration(c.IntDefault("mcp.discovery.cache_ttl", 3600)) * time.Second
	}
	if l.MaxCandidates > 100 || l.MaxCandidates < l.MaxProbes || l.MaxProbes < l.Concurrency || l.Concurrency < 1 || l.MaxResults < 1 || l.MaxResults > l.MaxProbes || l.TimeoutMS < 1000 || l.TimeoutMS > 30000 || l.total < time.Duration(l.TimeoutMS)*time.Millisecond || l.total > time.Minute || l.cache <= 0 || l.cache > 24*time.Hour {
		return l, mcp.ErrUnavailable
	}
	quota, err := mcp.ParseLimits(runtimeconfig.Value("GEMSNOTE_MCP_LIMITS"))
	if err != nil {
		return l, mcp.ErrUnavailable
	}
	l.Concurrency = min(l.Concurrency, quota.UserConcurrency, quota.ServiceConcurrency)
	return l, nil
}

type MCPDiscoverySuggestion struct {
	ID               string `json:"suggestionId,omitempty"`
	Endpoint         string `json:"endpoint,omitempty"`
	Name             string `json:"name"`
	Website          string `json:"website,omitempty"`
	DocumentationURL string `json:"documentationUrl,omitempty"`
}

type MCPDiscoverySearchInput struct {
	WebFor      string                   `json:"webFor"`
	Queries     []string                 `json:"queries"`
	Fallback    []string                 `json:"fallbackQueries"`
	Suggestions []MCPDiscoverySuggestion `json:"aiSuggestions"`
}

type MCPDiscoveryCandidate struct {
	mcp.RegistryCandidate
	ID               string   `json:"candidateId"`
	Sources          []string `json:"sources"`
	DocumentationURL string   `json:"documentationUrl,omitempty"`
	FreeEvidence     string   `json:"freeEvidence,omitempty"`
	DeclaredAuth     string   `json:"declaredAuth,omitempty"`
	KeyHeader        string   `json:"keyHeader,omitempty"`
	CapabilityNotes  string   `json:"capabilityNotes,omitempty"`
	CredentialURL    string   `json:"credentialUrl,omitempty"`
}

const discoverySessionTTL = time.Hour

type discoverySession struct {
	Queries    []string
	Web        bool
	Candidates []MCPDiscoveryCandidate
	Pending    []MCPDiscoverySuggestion
	Confirmed  map[string]string
	Results    map[string]mcp.DiscoveryResult
	Deadline   time.Time
	Expires    time.Time
}

func MCPDiscoverySearch(ctx context.Context, store mcp.Store, owner string, limits MCPDiscoveryLimits, in MCPDiscoverySearchInput) (map[string]interface{}, error) {
	webEnabled := revel.Config == nil || revel.Config.BoolDefault("mcp.discovery.web.enabled", true)
	if in.WebFor != "" {
		if !webEnabled {
			return nil, mcp.ErrDenied
		}
		parent, err := loadDiscovery(owner, in.WebFor)
		if err != nil {
			return nil, err
		}
		if parent.Web || len(parent.Queries) == 0 {
			return nil, mcp.ErrInvalid
		}
		key := runtimeconfig.Value("GEMSNOTE_MCP_DISCOVERY_WEB_BRAVE_KEY")
		cacheKey := fmt.Sprintf("gemsnote:mcp:web:v2:%s:%x", owner, sha256.Sum256([]byte(strings.Join(parent.Queries, "\x00")+"\x00"+key)))
		var leads []mcp.WebLead
		status := "ok"
		if !readDiscoveryJSON(cacheKey, &leads) {
			leads, status = mcp.WebSearch(ctx, parent.Queries, key)
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			if status == "ok" {
				writeDiscoveryJSON(cacheKey, 10*time.Minute, leads)
			}
		}
		endpoints := make([]string, 0, len(leads))
		for _, lead := range leads {
			endpoints = append(endpoints, lead.Endpoint)
		}
		blocked, err := store.DiscoveryFailures(ctx, endpoints)
		if err != nil {
			return nil, mcp.ErrUnavailable
		}
		return saveWebSearch(owner, limits, parent, leads, status, blocked)
	}
	if len(in.Queries) < 1 || len(in.Queries) > 6 || len(in.Fallback) > 3 || len(in.Suggestions) > 8 {
		return nil, mcp.ErrInvalid
	}
	seen := map[string]bool{}
	normalize := func(queries []string) ([]string, error) {
		out := make([]string, 0, len(queries))
		for _, q := range queries {
			q = strings.TrimSpace(q)
			key := strings.ToLower(q)
			if n := utf8.RuneCountInString(q); n < 3 || n > 80 {
				return nil, mcp.ErrInvalid
			}
			if !seen[key] {
				seen[key] = true
				out = append(out, q)
			}
		}
		return out, nil
	}
	queries, err := normalize(in.Queries)
	if err != nil {
		return nil, err
	}
	fallback, err := normalize(in.Fallback)
	if err != nil {
		return nil, err
	}

	pending := make([]MCPDiscoverySuggestion, 0)
	for _, idea := range in.Suggestions {
		idea.Name = strings.TrimSpace(idea.Name)
		if idea.Name == "" || len(idea.Name) > 120 {
			continue
		}
		idea.Website = discoveryDocsURL(idea.Website)
		idea.DocumentationURL = discoveryDocsURL(idea.DocumentationURL)
		// This is a display hint. Only Confirm may admit an endpoint for probing.
		idea.Endpoint = strings.TrimSpace(idea.Endpoint)
		if len(idea.Endpoint) > 2048 || strings.ContainsAny(idea.Endpoint, "?#{}<>") || idea.Endpoint == idea.Website || idea.Endpoint == idea.DocumentationURL {
			idea.Endpoint = ""
		}
		idea.Endpoint = discoveryDocsURL(idea.Endpoint)
		if idea.Website == "" && idea.DocumentationURL == "" && idea.Endpoint == "" {
			continue
		}
		idea.ID = bson.NewObjectId().Hex()
		pending = append(pending, idea)
	}

	state := discoverySession{Queries: queries, Candidates: []MCPDiscoveryCandidate{}, Pending: pending, Confirmed: map[string]string{}, Results: map[string]mcp.DiscoveryResult{}}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	found := map[string]bool{}
	good, failed := 0, 0
	truncated := false
	search := func(words []string) error {
		type searchResult struct {
			mcp.RegistryResult
			error
		}
		results := make([]searchResult, len(words))
		var wg sync.WaitGroup
		for i, q := range words {
			wg.Add(1)
			go func() {
				defer wg.Done()
				results[i].RegistryResult, results[i].error = mcp.RegistrySearch(ctx, []string{q})
			}()
		}
		wg.Wait()
		var endpoints []string
		for i, r := range results {
			for j, candidate := range r.Candidates {
				endpoint, err := mcp.DiscoveryEndpoint(candidate.Endpoint)
				if err != nil {
					endpoint = ""
				} else {
					endpoints = append(endpoints, endpoint)
				}
				results[i].Candidates[j].Endpoint = endpoint
			}
			if r.error != nil {
				failed++
			} else {
				good++
			}
			truncated = truncated || r.Truncated
		}
		blocked, err := store.DiscoveryFailures(ctx, endpoints)
		if err != nil {
			return mcp.ErrUnavailable
		}
		for row := 0; ; row++ {
			more := false
			for _, r := range results {
				if row >= len(r.Candidates) {
					continue
				}
				more = true
				candidate := r.Candidates[row]
				endpoint := candidate.Endpoint
				if endpoint == "" || found[endpoint] || blocked[endpoint] {
					continue
				}
				found[endpoint] = true
				if len(state.Candidates) >= limits.MaxCandidates {
					truncated = true
					continue
				}
				candidate.Endpoint = endpoint
				state.Candidates = append(state.Candidates, MCPDiscoveryCandidate{RegistryCandidate: candidate, ID: bson.NewObjectId().Hex(), Sources: []string{"registry"}, DocumentationURL: firstDiscoveryURL(candidate.OfficialURL, candidate.Source)})
			}
			if !more {
				break
			}
		}
		return nil
	}
	if err := search(queries); err != nil {
		return nil, err
	}
	if len(state.Candidates) < limits.MaxProbes && ctx.Err() == nil {
		if err := search(fallback); err != nil {
			return nil, err
		}
	}
	endpoints := make([]string, 0, len(pending))
	for _, idea := range pending {
		if endpoint, err := mcp.DiscoveryEndpoint(idea.Endpoint); err == nil {
			endpoints = append(endpoints, endpoint)
		}
	}
	blocked, err := store.DiscoveryFailures(ctx, endpoints)
	if err != nil {
		return nil, mcp.ErrUnavailable
	}
	state.Pending = state.Pending[:0]
	for _, idea := range pending {
		endpoint, _ := mcp.DiscoveryEndpoint(idea.Endpoint)
		if !blocked[endpoint] {
			state.Pending = append(state.Pending, idea)
		}
	}
	status := "ok"
	if good == 0 {
		status = "unavailable"
	} else if failed > 0 {
		status = "partial"
	}
	if good == 0 && len(state.Pending) == 0 && !webEnabled {
		return nil, mcp.ErrRegistry
	}
	state.Expires = time.Now().Add(discoverySessionTTL)
	id := bson.NewObjectId().Hex()
	if err := saveDiscovery(owner, id, state, ""); err != nil {
		return nil, err
	}
	return map[string]interface{}{"Ok": true, "searchId": id, "limits": limits, "candidates": state.Candidates, "pending": state.Pending, "truncated": truncated, "registryStatus": status, "webEnabled": webEnabled}, nil
}

func saveWebSearch(owner string, limits MCPDiscoveryLimits, parent discoverySession, leads []mcp.WebLead, status string, blocked map[string]bool) (map[string]interface{}, error) {
	seen := map[string]bool{}
	for _, c := range parent.Candidates {
		if _, checked := parent.Results[c.ID]; checked {
			seen[c.Endpoint] = true
		}
	}
	for _, p := range parent.Pending {
		seen[p.Endpoint] = true
	}
	state := discoverySession{Web: true, Candidates: []MCPDiscoveryCandidate{}, Pending: []MCPDiscoverySuggestion{}, Confirmed: map[string]string{}, Results: map[string]mcp.DiscoveryResult{}, Expires: time.Now().Add(discoverySessionTTL)}
	for _, lead := range leads {
		if seen[lead.Endpoint] || blocked[lead.Endpoint] {
			continue
		}
		seen[lead.Endpoint] = true
		state.Pending = append(state.Pending, MCPDiscoverySuggestion{ID: bson.NewObjectId().Hex(), Name: lead.Name, Endpoint: lead.Endpoint, DocumentationURL: lead.Document})
	}
	id := bson.NewObjectId().Hex()
	if err := saveDiscovery(owner, id, state, ""); err != nil {
		return nil, err
	}
	return map[string]interface{}{"Ok": true, "searchId": id, "limits": limits, "candidates": state.Candidates, "pending": state.Pending, "webStatus": status}, nil
}

func firstDiscoveryURL(preferred, fallback string) string {
	if official := discoveryDocsURL(preferred); official != "" {
		return official
	}
	return fallback
}

func discoveryDocsURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > 2048 || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	return u.String()
}

func discoveryKey(owner, id string) string { return "gemsnote:mcp:discovery:" + owner + ":" + id }

func loadDiscovery(owner, id string) (discoverySession, error) {
	var state discoverySession
	if !bson.IsObjectIdHex(id) || !bson.IsObjectIdHex(owner) {
		return state, mcp.ErrNotFound
	}
	c, err := mailConnect()
	if err != nil {
		return state, mcp.ErrUnavailable
	}
	defer c.Close()
	raw, err := redis.Bytes(c.Do("GET", discoveryKey(owner, id)))
	if err == redis.ErrNil {
		return state, mcp.ErrNotFound
	}
	if err != nil || json.Unmarshal(raw, &state) != nil {
		return state, mcp.ErrUnavailable
	}
	return state, nil
}

func saveDiscovery(owner, id string, state discoverySession, lease string) error {
	raw, err := json.Marshal(state)
	if err != nil {
		return mcp.ErrUnavailable
	}
	c, err := mailConnect()
	if err != nil {
		return mcp.ErrUnavailable
	}
	defer c.Close()
	ttl := int(time.Until(state.Expires).Seconds())
	if ttl <= 0 {
		return mcp.ErrNotFound
	}
	key := discoveryKey(owner, id)
	if lease == "" {
		_, err = c.Do("SETEX", key, ttl, raw)
	} else {
		const script = `if redis.call('GET',KEYS[2])~=ARGV[1] or redis.call('EXISTS',KEYS[1])==0 then return 0 end
return redis.call('SETEX',KEYS[1],ARGV[2],ARGV[3])`
		_, err = redis.String(c.Do("EVAL", script, 2, key, key+":lock", lease, ttl, raw))
	}
	if err != nil {
		return mcp.ErrUnavailable
	}
	return nil
}

func lockDiscovery(owner, id string) (string, func(), error) {
	if !bson.IsObjectIdHex(id) || !bson.IsObjectIdHex(owner) {
		return "", nil, mcp.ErrNotFound
	}
	c, err := mailConnect()
	if err != nil {
		return "", nil, mcp.ErrUnavailable
	}
	defer c.Close()
	key := discoveryKey(owner, id) + ":lock"
	lease := bson.NewObjectId().Hex()
	_, err = redis.String(c.Do("SET", key, lease, "NX", "EX", 90))
	if err == redis.ErrNil {
		return "", nil, mcp.ErrConflict
	}
	if err != nil {
		return "", nil, mcp.ErrUnavailable
	}
	return lease, func() {
		c, err := mailConnect()
		if err == nil {
			defer c.Close()
			c.Do("EVAL", `if redis.call('GET',KEYS[1])==ARGV[1] then return redis.call('DEL',KEYS[1]) end`, 1, key, lease)
		}
	}, nil
}

func MCPDiscoveryConfirm(ctx context.Context, store mcp.Store, owner, id, suggestion, endpoint, auth, header, freeEvidence, capabilityNotes, credentialURL string) (MCPDiscoveryCandidate, error) {
	lease, unlock, err := lockDiscovery(owner, id)
	if err != nil {
		return MCPDiscoveryCandidate{}, err
	}
	defer unlock()
	state, err := loadDiscovery(owner, id)
	if err != nil {
		return MCPDiscoveryCandidate{}, err
	}
	if !state.Deadline.IsZero() {
		return MCPDiscoveryCandidate{}, mcp.ErrConflict
	}
	for _, candidate := range state.Candidates {
		if candidate.ID == state.Confirmed[suggestion] {
			return candidate, nil
		}
	}
	for _, idea := range state.Pending {
		if idea.ID != suggestion {
			continue
		}
		endpoint, err := mcp.DiscoveryEndpoint(strings.TrimSpace(endpoint))
		if err != nil {
			return MCPDiscoveryCandidate{}, err
		}
		destination, _ := url.Parse(endpoint)
		resolveCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err = mcp.PublicPolicy(destination).CheckPublicHost(resolveCtx, destination.Hostname(), destination.Scheme)
		cancel()
		if err != nil {
			return MCPDiscoveryCandidate{}, mcp.ErrEndpoint
		}
		blocked, err := store.DiscoveryFailures(ctx, []string{endpoint})
		if err != nil {
			return MCPDiscoveryCandidate{}, mcp.ErrUnavailable
		}
		if blocked[endpoint] {
			return MCPDiscoveryCandidate{}, mcp.ErrRemote
		}
		candidate := MCPDiscoveryCandidate{RegistryCandidate: mcp.RegistryCandidate{Name: idea.Name, Endpoint: endpoint, Headers: []string{}}, ID: bson.NewObjectId().Hex(), Sources: []string{"ai"}, DocumentationURL: idea.DocumentationURL}
		if state.Web {
			candidate.Sources = []string{"web"}
			candidate.Description = idea.Name + " MCP · " + idea.DocumentationURL
			if endpoint != idea.Endpoint {
				candidate.Sources = []string{"manual"}
				candidate.DocumentationURL = ""
				candidate.Description = ""
			}
		}
		switch auth {
		case "", "none":
		case "oauth", "bearer":
			candidate.DeclaredAuth = auth
		case "api_key":
			candidate.DeclaredAuth, candidate.KeyHeader = auth, strings.TrimSpace(header)
			if !mcp.DiscoveryKeyHeader(candidate.KeyHeader) {
				return MCPDiscoveryCandidate{}, mcp.ErrInvalid
			}
		default:
			return MCPDiscoveryCandidate{}, mcp.ErrInvalid
		}
		candidate.CapabilityNotes = strings.TrimSpace(capabilityNotes)
		if len(candidate.CapabilityNotes) > 2000 {
			return MCPDiscoveryCandidate{}, mcp.ErrInvalid
		}
		candidate.FreeEvidence = discoveryDocsURL(freeEvidence)
		candidate.CredentialURL = discoveryDocsURL(credentialURL)
		if credentialURL != "" && candidate.CredentialURL == "" {
			return MCPDiscoveryCandidate{}, mcp.ErrInvalid
		}
		if freeEvidence != "" && candidate.FreeEvidence == "" {
			return MCPDiscoveryCandidate{}, mcp.ErrInvalid
		}
		if candidate.DocumentationURL == "" {
			candidate.DocumentationURL = idea.Website
		}
		found := false
		for i, row := range state.Candidates {
			if row.Endpoint != endpoint {
				continue
			}
			row.DeclaredAuth, row.KeyHeader, row.FreeEvidence, row.CapabilityNotes, row.CredentialURL = candidate.DeclaredAuth, candidate.KeyHeader, candidate.FreeEvidence, candidate.CapabilityNotes, candidate.CredentialURL
			candidate = row
			if len(candidate.Sources) == 1 && candidate.Sources[0] == "registry" {
				candidate.Sources = append(candidate.Sources, "ai")
			}
			state.Candidates[i] = candidate
			found = true
			break
		}
		if !found {
			state.Candidates = append(state.Candidates, candidate)
		}
		state.Confirmed[suggestion] = candidate.ID
		return candidate, saveDiscovery(owner, id, state, lease)
	}
	return MCPDiscoveryCandidate{}, mcp.ErrNotFound
}

type discoveryPreview struct {
	Tools     []mcp.Tool
	TestToken string
}

func MCPDiscoveryPreview(owner, id, candidate string) ([]mcp.Tool, string, error) {
	state, err := loadDiscovery(owner, id)
	if err != nil {
		return nil, "", err
	}
	result, ok := state.Results[candidate]
	if !ok || !result.PreviewAvailable || time.Since(result.CheckedAt) >= 10*time.Minute {
		return nil, "", mcp.ErrTestRequired
	}
	var preview discoveryPreview
	if !readDiscoveryJSON(discoveryKey(owner, id)+":preview:"+candidate, &preview) {
		return nil, "", mcp.ErrTestRequired
	}
	return preview.Tools, preview.TestToken, nil
}

func readDiscoveryJSON(key string, value interface{}) bool {
	c, err := mailConnect()
	if err != nil {
		return false
	}
	defer c.Close()
	raw, err := redis.Bytes(c.Do("GET", key))
	return err == nil && json.Unmarshal(raw, value) == nil
}

func writeDiscoveryJSON(key string, ttl time.Duration, value interface{}) bool {
	raw, err := json.Marshal(value)
	if err != nil || ttl < time.Second {
		return false
	}
	c, err := mailConnect()
	if err != nil {
		return false
	}
	defer c.Close()
	_, err = c.Do("SETEX", key, int(ttl.Seconds()), raw)
	return err == nil
}

func MCPDiscoveryProbe(ctx context.Context, store mcp.Store, owner, id string, ids []string, limits MCPDiscoveryLimits) (map[string]interface{}, error) {
	if len(ids) == 0 || len(ids) > limits.Concurrency {
		return nil, mcp.ErrInvalid
	}
	lease, unlock, err := lockDiscovery(owner, id)
	if err != nil {
		return nil, err
	}
	defer unlock()
	state, err := loadDiscovery(owner, id)
	if err != nil {
		return nil, err
	}
	known := map[string]MCPDiscoveryCandidate{}
	for _, candidate := range state.Candidates {
		known[candidate.ID] = candidate
	}
	seen := map[string]bool{}
	var pending []MCPDiscoveryCandidate
	for _, key := range ids {
		row, ok := known[key]
		if !ok || seen[key] {
			return nil, mcp.ErrInvalid
		}
		seen[key] = true
		if _, done := state.Results[key]; !done {
			pending = append(pending, row)
		}
	}
	if len(state.Results)+len(pending) > limits.MaxProbes {
		return nil, mcp.ErrLimit
	}
	endpoints := make([]string, 0, len(pending))
	for _, candidate := range pending {
		endpoints = append(endpoints, candidate.Endpoint)
	}
	blocked, err := store.DiscoveryFailures(ctx, endpoints)
	if err != nil {
		return nil, mcp.ErrUnavailable
	}
	if state.Deadline.IsZero() {
		state.Deadline = time.Now().Add(limits.total)
	}
	ctx, cancel := context.WithDeadline(ctx, state.Deadline)
	defer cancel()
	type finished struct {
		result mcp.DiscoveryResult
		err    error
	}
	out := make(chan finished, len(pending))
	for _, candidate := range pending {
		if blocked[candidate.Endpoint] {
			out <- finished{result: mcp.DiscoveryResult{CandidateID: candidate.ID}}
			continue
		}
		go func() {
			if ctx.Err() != nil {
				out <- finished{err: ctx.Err()}
				return
			}
			destination, err := url.Parse(candidate.Endpoint)
			if err != nil {
				out <- finished{err: mcp.ErrInvalid}
				return
			}
			cacheKey := fmt.Sprintf("gemsnote:mcp:discovery:public:v4:%t:%x", mcp.PublicPolicy(destination).AllowFakeIP, sha256.Sum256([]byte(candidate.Endpoint)))
			registry := candidate.RegistryCandidate
			switch candidate.DeclaredAuth {
			case "api_key":
				registry.Headers = []string{candidate.KeyHeader}
				registry.DocumentedKey = true
			case "bearer":
				registry.Headers = []string{"Authorization"}
				registry.StaticBearer = true
				registry.DocumentedBearer = true
			case "oauth":
				registry.DeclaredOAuth = true
			}
			if candidate.DeclaredAuth != "" || len(registry.Headers) != 0 {
				cacheKey += fmt.Sprintf(":%x", sha256.Sum256([]byte(fmt.Sprintf("%v:%t:%t", registry.Headers, registry.StaticBearer, registry.DeclaredOAuth))))
			}
			var result mcp.DiscoveryResult
			if readDiscoveryJSON(cacheKey, &result) {
				result.CandidateID = candidate.ID
				out <- finished{result: result}
				return
			}
			release, err := ReserveMCPPreview(ctx, owner)
			if err != nil {
				out <- finished{err: err}
				return
			}
			defer release()
			probeCtx, stop := context.WithTimeout(ctx, time.Duration(limits.TimeoutMS)*time.Millisecond)
			result, tools, proof := store.DiscoverCandidate(probeCtx, owner, registry)
			stop()
			if result.Access == "" && ctx.Err() != nil {
				out <- finished{err: ctx.Err()}
				return
			}
			if candidate.DeclaredAuth != "" && result.Access == "anonymous" {
				result.Access, result.Verification, result.CapabilitySource = candidate.DeclaredAuth, "auth_required", "official_docs"
				result.Header, result.Tools, result.ToolCount, result.PreviewAvailable = candidate.KeyHeader, nil, 0, false
				proof, tools = "", nil
			}
			if candidate.DeclaredAuth != "" && result.Access != "" && result.Access != "anonymous" {
				result.CapabilitySource = "official_docs"
			}
			// A completed check should survive the browser closing the wizard.
			saveCtx, cancelSave := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
			err = store.SaveDiscoveryCheck(saveCtx, candidate.Endpoint, result)
			cancelSave()
			if err != nil {
				out <- finished{err: mcp.ErrUnavailable}
				return
			}
			if result.Access != "" {
				cached := result
				cached.PreviewAvailable = false
				writeDiscoveryJSON(cacheKey, limits.cache, cached)
			}
			result.CandidateID = candidate.ID
			if proof != "" {
				result.PreviewAvailable = writeDiscoveryJSON(discoveryKey(owner, id)+":preview:"+candidate.ID, min(time.Until(state.Expires), 10*time.Minute), discoveryPreview{tools, proof})
			}
			out <- finished{result: result}
		}()
	}
	quotaLimited, storageFailed := false, false
	for range pending {
		item := <-out
		switch item.err {
		case nil:
			state.Results[item.result.CandidateID] = item.result
		case mcp.ErrLimit:
			quotaLimited = true
		case mcp.ErrUnavailable:
			storageFailed = true
		}
	}
	if err := saveDiscovery(owner, id, state, lease); err != nil {
		return nil, err
	}
	if storageFailed {
		return nil, mcp.ErrUnavailable
	}
	results := make([]mcp.DiscoveryResult, 0, len(ids))
	for _, key := range ids {
		if r := state.Results[key]; r.Access != "" {
			results = append(results, r)
		}
	}
	hidden := 0
	for _, r := range state.Results {
		if r.Access == "" {
			hidden++
		}
	}
	return map[string]interface{}{"Ok": true, "results": results, "progress": map[string]int{"checked": len(state.Results), "hidden": hidden}, "timedOut": !time.Now().Before(state.Deadline), "quotaLimited": quotaLimited}, nil
}
