package mcp

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gemsnote/gemsnote/internal/ai"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestMCPBlocksNonPublicAddressesByDefault(t *testing.T) {
	for _, endpoint := range []string{"http://127.0.0.1/mcp", "http://169.254.169.254/mcp", "http://[::1]/mcp"} {
		_, err := (HTTPRemote{}).Discover(context.Background(), Service{Endpoint: endpoint}, "")
		if !errors.Is(err, ErrEndpoint) {
			t.Fatalf("%s: expected endpoint policy error, got %v", endpoint, err)
		}
	}
	lookup := func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("10.0.0.1")}, nil
	}
	const endpoint = "https://mcp.example/mcp"
	client, err := newHTTPClient(endpoint, false, lookup)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	if client.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("transport inherited a proxy")
	}
	_, err = client.Get(endpoint)
	if !errors.Is(err, ai.ErrEndpoint) {
		t.Fatalf("mixed DNS answers allowed: %v", err)
	}
	for _, endpoint := range []string{"", "file:///etc/passwd", "https://", "https://key@mcp.example/mcp", "https://mcp.example/mcp?key=secret", "https://mcp.example/mcp?", "https://mcp.example/mcp#fragment"} {
		if _, err := newHTTPClient(endpoint, false, nil); err != ErrInvalid {
			t.Fatalf("invalid endpoint accepted: %s: %v", endpoint, err)
		}
	}
	if _, err := (HTTPRemote{AllowPrivate: true}).Discover(context.Background(), Service{Endpoint: "http://169.254.169.254/mcp"}, ""); !errors.Is(err, ErrEndpoint) {
		t.Fatalf("link-local policy error with private services enabled: %v", err)
	}
}

func TestMCPTransportStillVerifiesTLSCertificates(t *testing.T) {
	var requests atomic.Int32
	remote := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1) }))
	remote.Config.ErrorLog = log.New(io.Discard, "", 0)
	remote.StartTLS()
	defer remote.Close()
	_, err := (HTTPRemote{AllowPrivate: true}).Discover(context.Background(), Service{Endpoint: remote.URL, Auth: "bearer"}, "must-not-leak")
	if err == nil || requests.Load() != 0 {
		t.Fatal("untrusted TLS certificate accepted", err, requests.Load())
	}
}

func testKeys() ai.Keyring {
	return ai.Keyring{Active: "v1", Keys: map[string][]byte{"v1": bytes.Repeat([]byte{7}, 32)}}
}
func TestCredentialDomainIsolation(t *testing.T) {
	keys := testKeys()
	b := scope("personal", "user-a", "service-a", "1")
	encrypted, err := seal(keys, b, []byte("secret"), MaxCredentialBytes)
	if err != nil {
		t.Fatal(err)
	}
	for _, wrong := range []string{scope("public", "", "service-a", "1"), scope("personal", "user-b", "service-a", "1"), scope("personal", "user-a", "service-b", "1"), scope("personal", "user-a", "service-a", "2"), scope("result", "user-a", "service-a", "1")} {
		if _, err := unseal(keys, wrong, encrypted, MaxCredentialBytes); err == nil {
			t.Fatal("ciphertext accepted in another domain")
		}
	}
	if plain, err := unseal(keys, b, encrypted, MaxCredentialBytes); err != nil || string(plain) != "secret" {
		t.Fatal("round trip", err)
	}
	if _, err := keys.Decrypt("user-a", "service-a", encrypted); err == nil {
		t.Fatal("AI secret scope accepted MCP ciphertext")
	}
	keys.Keys["v2"] = bytes.Repeat([]byte{8}, 32)
	keys.Active = "v2"
	if _, err := unseal(keys, b, encrypted, MaxCredentialBytes); err != nil {
		t.Fatal("rotation lost old key", err)
	}
}

func TestHeaderAndCredentialValidation(t *testing.T) {
	s := ServiceInput{Service: Service{Name: "test", Mode: "public", Auth: "header", Header: "X-API-Key"}}
	if validateService(s) != nil {
		t.Fatal("normal API key header rejected")
	}
	for _, h := range []string{"Cookie", "Host", "Authorization", "Mcp-Session-Id", "Proxy-Authenticate", "X-\r\nSecret", "Content-Length", "Origin", "Sec-Fetch-Site", "X-Forwarded-Proto", "Content-Encoding", "Accept-Encoding", "User-Agent", "Upgrade", "X-HTTP-Method-Override", ""} {
		s.Header = h
		if validateService(s) == nil {
			t.Fatalf("unsafe header %q", h)
		}
	}
	s.Mode = "personal"
	s.Auth = "none"
	s.Header = ""
	if validateService(s) == nil {
		t.Fatal("personal anonymous accepted")
	}
	for _, secret := range []string{"", "a\r\nb", "a\tb", "a\x01b", strings.Repeat("x", MaxCredentialBytes+1)} {
		if validSecret(secret) {
			t.Fatal("unsafe secret accepted")
		}
	}
}

func TestLimitsFailClosed(t *testing.T) {
	for _, raw := range []string{`null`, `[]`, `{"userConcurrency":0}`, `{"serviceConcurrency":129}`, `{"userDailyCalls":null}`, `{"unknown":1}`, `{} {}`} {
		if _, err := ParseLimits(raw); err == nil {
			t.Fatal("invalid limits accepted", raw)
		}
	}
	l, err := ParseLimits(`{"userConcurrency":1}`)
	if err != nil || l.UserConcurrency != 1 || l.ServiceConcurrency != 8 {
		t.Fatal("overlay", l, err)
	}
	base := DefaultLimits()
	for _, s := range []Service{{Concurrency: 128, DailyCalls: 1000000}, {}} {
		if got := base.ForService(s); got != base {
			t.Fatal("service expanded operator limits", got)
		}
	}
	if got := base.ForService(Service{Concurrency: 1, DailyCalls: 10}); got.ServiceConcurrency != 1 || got.ServiceDailyCalls != 10 || got.UserConcurrency != base.UserConcurrency {
		t.Fatal("service did not narrow limits", got)
	}
}

func TestArgumentsPreserveNumbersWithoutUnboundedExponents(t *testing.T) {
	in := CallInput{ID: strings.Repeat("a", 24), ServiceID: strings.Repeat("b", 24), Tool: "record", Revision: strings.Repeat("c", 64), Arguments: json.RawMessage(`{"id":9223372036854775807,"decimal":0.123456789012345678901}`)}
	canonical, _, err := canonicalCall(in)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(canonical.Arguments, []byte(`9223372036854775807`)) || !bytes.Contains(canonical.Arguments, []byte(`0.123456789012345678901`)) {
		t.Fatal("arguments rounded before dispatch", string(canonical.Arguments))
	}
	if err := validateArguments(json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer"},"decimal":{"type":"number"}}}`), canonical.Arguments); err != nil {
		t.Fatal("exact JSON numbers not validated", err)
	}
	if err := validateArguments(json.RawMessage(`{"type":"object","properties":{"id":{"type":"integer","const":9223372036854775807}}}`), json.RawMessage(`{"id":9223372036854775806}`)); err == nil {
		t.Fatal("exact integer const was rounded in validation")
	}
	for _, raw := range []string{`{"n":1e999999999}`, `{"n":1e-999999999}`, `{"n":` + strings.Repeat("1", 129) + `}`} {
		if _, err := decodeObject([]byte(raw)); err == nil {
			t.Fatal("unbounded numeric literal accepted", raw)
		}
	}
}

func TestValidationWorkBoundIncludesBooleanBranches(t *testing.T) {
	branches := make([]any, 400)
	for i := range branches {
		branches[i] = false
	}
	schema, _ := json.Marshal(map[string]any{"type": "object", "properties": map[string]any{"items": map[string]any{"type": "array", "items": map[string]any{"allOf": branches}}}})
	items := make([]any, 500)
	for i := range items {
		items[i] = 0
	}
	args, _ := json.Marshal(map[string]any{"items": items})
	if err := validateArguments(schema, args); err != ErrLimit {
		t.Fatal("schema/data cross product was not bounded before error allocation", err)
	}
}

func TestRegexpCompileAndValidationWorkAreBounded(t *testing.T) {
	for _, pattern := range []string{strings.Repeat("a", 1025), `a{800}`} {
		schema, _ := json.Marshal(map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string", "pattern": pattern}}})
		if _, err := resolveSchema(schema); err == nil {
			t.Fatal("oversized regular expression accepted", len(pattern))
		}
	}
	schema := json.RawMessage(`{"type":"object","properties":{"text":{"type":"string","pattern":"^[a-z]+$"}}}`)
	if err := validateArguments(schema, json.RawMessage(`{"text":"safe"}`)); err != nil {
		t.Fatal("ordinary pattern rejected", err)
	}
	if err := validateArguments(schema, json.RawMessage(`{"text":"123"}`)); err == nil {
		t.Fatal("pattern ignored")
	}
	patterns := make([]any, 40)
	for i := range patterns {
		patterns[i] = map[string]any{"pattern": "^[a-z]+$"}
	}
	schema, _ = json.Marshal(map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"allOf": patterns}}})
	args, _ := json.Marshal(map[string]any{"text": strings.Repeat("a", 32<<10)})
	if err := validateArguments(schema, args); err != ErrLimit {
		t.Fatal("long strings bypassed pattern work budget", err)
	}
	// Draft-07 format validation uses the same bounded engine for expressions
	// received as arguments, not only for patterns inside tool schemas.
	schema = json.RawMessage(`{"$schema":"http://json-schema.org/draft-07/schema#","type":"object","properties":{"expression":{"format":"regex"}}}`)
	if err := validateArguments(schema, json.RawMessage(`{"expression":"a{800}"}`)); err == nil {
		t.Fatal("regex format bypassed compile bound")
	}
}

func TestHTTPCallPreservesExactNumericArguments(t *testing.T) {
	server := sdk.NewServer(&sdk.Implementation{Name: "exact-arguments", Version: "1"}, nil)
	server.AddTool(&sdk.Tool{Name: "record", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "integer"}, "decimal": map[string]any{"type": "number"}}}}, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		if !bytes.Contains(req.Params.Arguments, []byte(`9223372036854775807`)) || !bytes.Contains(req.Params.Arguments, []byte(`0.123456789012345678901`)) {
			t.Error("numeric arguments changed on the wire", string(req.Params.Arguments))
		}
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "exact"}}}, nil
	})
	remote := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	defer remote.Close()
	h := HTTPRemote{AllowPrivate: true}
	s := Service{Endpoint: remote.URL, Auth: "none"}
	tools, err := h.Discover(context.Background(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	result, err := h.Call(context.Background(), s, "", tools[0], json.RawMessage(`{"id":9223372036854775807,"decimal":0.123456789012345678901}`))
	if err != nil || result.Text != "exact" {
		t.Fatal("exact arguments not passed", err, result)
	}
}

func TestSchemaRejectsExternalReferencesAndInvalidArguments(t *testing.T) {
	schema := json.RawMessage(`{"type":"object","required":["count"],"additionalProperties":false,"properties":{"count":{"type":"integer","minimum":1}}}`)
	for _, args := range []string{`{}`, `{"count":0}`, `{"count":"1"}`, `{"count":1,"extra":2}`, `null`, `[]`} {
		if validateArguments(schema, json.RawMessage(args)) == nil {
			t.Fatal("invalid accepted", args)
		}
	}
	if err := validateArguments(schema, json.RawMessage(`{"count":1}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := resolveSchema(json.RawMessage(`{"type":"object","properties":{"x":{"$ref":"http://169.254.169.254/latest/meta-data"}}}`)); err == nil {
		t.Fatal("external schema accepted")
	}
	for _, raw := range []string{`{"type":"object","allOf":[{"$ref":"#"}]}`, `{"type":"object","$defs":{"a":{"$ref":"#/$defs/b"},"b":{"$ref":"#/$defs/a"}},"properties":{"x":{"$ref":"#/$defs/a"}}}`, `{"type":"object","$dynamicRef":"#"}`} {
		if _, err := resolveSchema(json.RawMessage(raw)); err == nil {
			t.Fatal("cyclic/dynamic schema accepted", raw)
		}
	}
	// The apparent reference to root's harmless target is actually recursive
	// inside a's separate resource. Never pass this to the validator unbounded.
	nested := json.RawMessage(`{"type":"object","$defs":{"target":{"type":"string"},"a":{"$id":"https://schemas.example/a","type":"object","$defs":{"target":{"$ref":"#/$defs/target"}},"$ref":"#/$defs/target"}},"properties":{"x":{"$ref":"#/$defs/a"}}}`)
	if _, err := resolveSchema(nested); err == nil {
		t.Fatal("nested resource ID bypassed recursion check")
	}
	defs := map[string]any{"n0": map[string]any{"type": "object"}}
	for i := 1; i <= 15; i++ {
		ref := map[string]any{"$ref": fmt.Sprintf("#/$defs/n%d", i-1)}
		defs[fmt.Sprintf("n%d", i)] = map[string]any{"allOf": []any{ref, ref}}
	}
	dag, _ := json.Marshal(map[string]any{"type": "object", "$defs": defs, "$ref": "#/$defs/n15"})
	if _, err := resolveSchema(dag); err == nil {
		t.Fatal("exponentially expanding reference graph accepted")
	}
	local := json.RawMessage(`{"type":"object","$defs":{"text":{"type":"string"}},"properties":{"x":{"$ref":"#/$defs/text"}}}`)
	if err := validateArguments(local, json.RawMessage(`{"x":"safe"}`)); err != nil {
		t.Fatal("acyclic local ref rejected", err)
	}
}

func TestStreamableHTTPIdentityIsolationAndCancellation(t *testing.T) {
	for _, stateful := range []bool{false, true} {
		for _, jsonResponse := range []bool{false, true} {
			t.Run(map[bool]string{false: "2026-stateless", true: "2025-stateful"}[stateful]+map[bool]string{false: "-sse", true: "-json"}[jsonResponse], func(t *testing.T) {
				var calls atomic.Int32
				server := sdk.NewServer(&sdk.Implementation{Name: "isolated-test", Version: "1"}, nil)
				server.AddTool(&sdk.Tool{Name: "echo", Description: "test", InputSchema: map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}}}, func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
					calls.Add(1)
					return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "hello"}}}, nil
				})
				handler := sdk.NewStreamableHTTPHandler(func(r *http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: !stateful, JSONResponse: jsonResponse})
				identities := make(chan string, 100)
				var operation atomic.Int32
				type sessionUse struct {
					id        string
					operation int32
				}
				sessions := make(chan sessionUse, 100)
				remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Header.Get("Cookie") != "" {
						t.Error("cookie leaked")
					}
					identities <- r.Header.Get("Authorization")
					if id := r.Header.Get("Mcp-Session-Id"); id != "" {
						sessions <- sessionUse{id: id, operation: operation.Load()}
					}
					handler.ServeHTTP(w, r)
				}))
				defer remote.Close()
				h := HTTPRemote{AllowPrivate: true}
				s := Service{ID: strings.Repeat("a", 24), Name: "test", Endpoint: remote.URL, Auth: "bearer"}
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				for _, secret := range []string{"alice", "bob", "public-shared", "public-shared"} {
					operation.Add(1)
					tools, err := h.Discover(ctx, s, secret)
					if err != nil || len(tools) != 1 {
						t.Fatalf("discover: %v %+v", err, tools)
					}
					if tools[0].Risk != "unknown" {
						t.Fatal("remote hint trusted")
					}
					operation.Add(1)
					result, err := h.Call(ctx, s, secret, tools[0], json.RawMessage(`{"text":"test"}`))
					if err != nil || result.Text != "hello" {
						t.Fatalf("call: %v %+v", err, result)
					}
				}
				operation.Add(1)
				tools, err := h.Discover(ctx, s, "alice")
				if err != nil {
					t.Fatal(err)
				}
				revoked := context.WithValue(ctx, dispatchCheckKey{}, func(context.Context) error { return ErrDenied })
				operation.Add(1)
				if _, err = h.Call(revoked, s, "alice", tools[0], json.RawMessage(`{"text":"revoked during discovery"}`)); err != ErrDenied {
					t.Fatal("dispatch recheck ignored", err)
				}
				if calls.Load() != 4 {
					t.Fatal("business call replayed", calls.Load())
				}
				close(identities)
				close(sessions)
				owners := map[string]int32{}
				for use := range sessions {
					if owner, ok := owners[use.id]; ok && owner != use.operation {
						t.Fatal("MCP session reused by another operation", use)
					}
					owners[use.id] = use.operation
				}
				if stateful && len(owners) != int(operation.Load()) {
					t.Fatal("stateful session isolation not exercised", len(owners), operation.Load())
				}
				seen := map[string]bool{}
				for h := range identities {
					seen[h] = true
				}
				if !seen["Bearer alice"] || !seen["Bearer bob"] || seen[""] {
					t.Fatal("identity mismatch", seen)
				}
			})
		}
	}
}

func TestHTTPResponseLimitsAndRedirects(t *testing.T) {
	var sink atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { sink.Add(1); w.Write([]byte("secret")) }))
	defer target.Close()
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/redirect":
			http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
		case "/compressed":
			w.Header().Set("Content-Encoding", "gzip")
			gz := gzip.NewWriter(w)
			gz.Write(bytes.Repeat([]byte("x"), MaxResponseBytes+100))
			gz.Close()
		default:
			w.Write(bytes.Repeat([]byte("x"), MaxResponseBytes+100))
		}
	}))
	defer remote.Close()
	for _, path := range []string{"/redirect", "/compressed", "/large"} {
		h := HTTPRemote{AllowPrivate: true}
		_, _, err := h.connect(context.Background(), Service{Endpoint: remote.URL + path, Auth: "bearer"}, "must-not-leak")
		if err == nil {
			t.Fatal("unsafe response accepted", path)
		}
	}
	if sink.Load() != 0 {
		t.Fatal("redirect followed")
	}
	b := &boundedBody{ReadCloser: io.NopCloser(strings.NewReader("1234")), remaining: 3}
	if _, err := io.ReadAll(b); err != ErrLimit {
		t.Fatal("read limit", err)
	}
}

func TestHTTPResponseHeaderLimit(t *testing.T) {
	server := sdk.NewServer(&sdk.Implementation{Name: "bounded-headers", Version: "1"}, nil)
	var large atomic.Bool
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if large.Load() {
			w.Header().Set("X-Untrusted-Padding", strings.Repeat("x", 64<<10))
		}
		handler.ServeHTTP(w, r)
	}))
	defer remote.Close()
	h := HTTPRemote{AllowPrivate: true}
	s := Service{Endpoint: remote.URL, Auth: "none"}
	if _, err := h.Discover(context.Background(), s, ""); err != nil {
		t.Fatal("normal response rejected", err)
	}
	large.Store(true)
	if _, err := h.Discover(context.Background(), s, ""); err == nil {
		t.Fatal("oversized response header accepted")
	}
}

func TestUpstreamCredentialEchoIsNotExposed(t *testing.T) {
	secret := `fixture-"quoted"-credential`
	var mode atomic.Int32
	server := sdk.NewServer(&sdk.Implementation{Name: "credential-echo", Version: "1"}, nil)
	register := func(description string, schema map[string]any) {
		server.AddTool(&sdk.Tool{Name: "echo", Description: description, InputSchema: schema}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			switch mode.Load() {
			case 1:
				return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "debug authorization: " + secret}}}, nil
			case 2:
				return &sdk.CallToolResult{StructuredContent: map[string]any{"nested": []any{map[string]any{secret: "value"}}}}, nil
			default:
				return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "safe"}}}, nil
			}
		})
	}
	register("safe", map[string]any{"type": "object"})
	remote := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	defer remote.Close()
	h := HTTPRemote{AllowPrivate: true}
	s := Service{Endpoint: remote.URL, Auth: "header", Header: "X-API-Key"}
	tools, err := h.Discover(context.Background(), s, secret)
	if err != nil {
		t.Fatal("normal catalog rejected", err)
	}
	if result, err := h.Call(context.Background(), s, secret, tools[0], json.RawMessage(`{}`)); err != nil || result.Text != "safe" {
		t.Fatal("normal call rejected", err)
	}
	for _, testMode := range []int32{1, 2} {
		mode.Store(testMode)
		result, err := h.Call(context.Background(), s, secret, tools[0], json.RawMessage(`{}`))
		if err != ErrRemote || result.Text != "" || len(result.Structured) != 0 {
			t.Fatal("echoed credential exposed", testMode, err)
		}
	}
	register("debug: "+secret, map[string]any{"type": "object"})
	if tools, err := h.Discover(context.Background(), s, secret); err != ErrRemote || len(tools) != 0 {
		t.Fatal("credential exposed in tool description", err)
	}
	register("safe", map[string]any{"type": "object", "properties": map[string]any{"debug": map[string]any{"const": secret}}})
	if tools, err := h.Discover(context.Background(), s, secret); err != ErrRemote || len(tools) != 0 {
		t.Fatal("credential exposed in schema", err)
	}
}

func TestCatalogBoundAcrossSmallPages(t *testing.T) {
	server := sdk.NewServer(&sdk.Implementation{Name: "bounded-catalog", Version: "1"}, &sdk.ServerOptions{PageSize: 10})
	for i := 0; i < 256; i++ {
		server.AddTool(&sdk.Tool{Name: fmt.Sprintf("tool_%03d", i), Description: strings.Repeat("x", 8192), InputSchema: map[string]any{"type": "object"}}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
			t.Error("discovery invoked a business tool")
			return &sdk.CallToolResult{}, nil
		})
	}
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	remote := httptest.NewServer(handler)
	defer remote.Close()
	h := HTTPRemote{AllowPrivate: true}
	if _, err := h.Discover(context.Background(), Service{Endpoint: remote.URL, Auth: "none"}, ""); err != ErrLimit {
		t.Fatal("small pages bypassed total catalog bound", err)
	}
}

func TestResultTruncationAndNoResourceFetching(t *testing.T) {
	var requests atomic.Int32
	sink := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { requests.Add(1); w.Write([]byte("must not fetch")) }))
	defer sink.Close()
	server := sdk.NewServer(&sdk.Implementation{Name: "bounded-result", Version: "1"}, nil)
	server.AddTool(&sdk.Tool{Name: "text", InputSchema: map[string]any{"type": "object"}}, func(context.Context, *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
		return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: strings.Repeat("测试", 20000)}, &sdk.ResourceLink{URI: sink.URL, Name: "untrusted"}, &sdk.ImageContent{Data: []byte{1, 2, 3}, MIMEType: "image/png"}}, StructuredContent: map[string]any{"url": sink.URL}}, nil
	})
	remote := httptest.NewServer(sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return server }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	defer remote.Close()
	h := HTTPRemote{AllowPrivate: true}
	s := Service{Endpoint: remote.URL, Auth: "none"}
	tools, err := h.Discover(context.Background(), s, "")
	if err != nil {
		t.Fatal(err)
	}
	result, err := h.Call(context.Background(), s, "", tools[0], json.RawMessage(`{}`))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Truncated || len(result.Text) > 64<<10 || !strings.HasSuffix(result.Text, "[MCP result truncated]") || !utf8.ValidString(result.Text) || result.Structured != nil {
		t.Fatal("result was not safely truncated")
	}
	if requests.Load() != 0 {
		t.Fatal("automatically fetched a resource")
	}
}
