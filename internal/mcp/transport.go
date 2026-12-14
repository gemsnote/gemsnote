package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/gemsnote/gemsnote/internal/ai"
	"github.com/gemsnote/gemsnote/internal/runtimeconfig"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/santhosh-tekuri/jsonschema/v6"
)

// Remote is replaceable by a deterministic isolated service in store tests.
// Implementations must never log upstream errors: providers may echo secrets.
type Remote interface {
	Discover(context.Context, Service, string) ([]Tool, error)
	Call(context.Context, Service, string, Tool, json.RawMessage) (Result, error)
}

type HTTPRemote struct {
	Version      string
	AllowPrivate bool
}

var ErrEndpoint = errors.New("mcpEndpointNotAllowed")

// Endpoint syntax is checked separately from the connection policy.
func validateEndpoint(raw string) error {
	if len(raw) > 2048 {
		return ErrInvalid
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.ForceQuery || (u.Scheme != "https" && u.Scheme != "http") || strings.ContainsAny(u.Host, "\\%\r\n") {
		return ErrInvalid
	}
	return nil
}

// Fake-IP is an explicit deployment option for trusted DNS proxies.
// Literal addresses and plaintext endpoints retain the normal address policy.
func PublicPolicy(u *url.URL) ai.OutboundPolicy {
	return ai.OutboundPolicy{
		AllowFakeIP: u.Scheme == "https" && net.ParseIP(u.Hostname()) == nil && runtimeconfig.Value("GEMSNOTE_MCP_ALLOW_FAKE_IP") == "true",
	}
}

func newHTTPClient(endpoint string, allowPrivate bool, lookup func(context.Context, string) ([]netip.Addr, error)) (*http.Client, error) {
	if err := validateEndpoint(endpoint); err != nil {
		return nil, err
	}
	u, _ := url.Parse(endpoint)
	policy := PublicPolicy(u)
	policy.Origins = []string{endpoint}
	policy.AllowHTTP = true
	policy.Lookup = lookup
	if allowPrivate {
		policy.PrivateOrigins = []string{endpoint}
	}
	client, err := policy.Client(endpoint)
	if err != nil {
		return nil, ErrEndpoint
	}
	client.Transport.(*http.Transport).MaxResponseHeaderBytes = 32 << 10
	return client, nil
}

type boundedBody struct {
	io.ReadCloser
	remaining int64
}

func (b *boundedBody) Read(p []byte) (int, error) {
	if b.remaining <= 0 {
		var extra [1]byte
		n, err := b.ReadCloser.Read(extra[:])
		if n > 0 {
			return 0, ErrLimit
		}
		return 0, err
	}
	if int64(len(p)) > b.remaining {
		p = p[:b.remaining]
	}
	n, err := b.ReadCloser.Read(p)
	b.remaining -= int64(n)
	return n, err
}

type fixedTransport struct {
	base    http.RoundTripper
	service Service
	secret  string
	ctx     context.Context
}

type scopedBody struct {
	io.ReadCloser
	stop   func() bool
	cancel context.CancelFunc
}

func (b *scopedBody) Close() error { b.stop(); b.cancel(); return b.ReadCloser.Close() }

func remoteError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, ai.ErrEndpoint) || errors.Is(err, ErrEndpoint) {
		return ErrEndpoint
	}
	if errors.Is(err, ErrLimit) {
		return ErrLimit
	}
	return ErrRemote
}

func (t fixedTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	// The SDK may negotiate protocol headers, but can never forward credentials
	// to a server-provided URL or carry a Gemsnote session cookie.
	if req.URL.String() != t.service.Endpoint || req.Host != "" && req.Host != req.URL.Host {
		return nil, ErrDenied
	}
	ctx, cancel := context.WithCancel(req.Context())
	if req.Method == http.MethodDelete {
		cancel()
		ctx, cancel = context.WithTimeout(req.Context(), time.Second)
	}
	stop := context.AfterFunc(t.ctx, cancel)
	if t.ctx.Err() != nil {
		stop()
		cancel()
		return nil, t.ctx.Err()
	}
	r := req.Clone(ctx)
	r.Header = req.Header.Clone()
	r.Header.Del("Cookie")
	r.Header.Del("Authorization")
	r.Header.Del("Proxy-Authorization")
	switch t.service.Auth {
	case "bearer":
		r.Header.Set("Authorization", "Bearer "+t.secret)
	case "header":
		r.Header.Set(t.service.Header, t.secret)
	}
	res, err := t.base.RoundTrip(r)
	if err != nil {
		safeErr := remoteError(ctx, err)
		stop()
		cancel()
		return nil, safeErr
	}
	if evidence, ok := t.ctx.Value(discoveryEvidenceKey{}).(chan discoveryChallenge); ok && (res.StatusCode == 401 || res.StatusCode == 403) {
		select {
		case evidence <- discoveryChallenge{status: res.StatusCode, header: res.Header.Get("WWW-Authenticate")}:
		default:
		}
	}
	if res.ContentLength > MaxResponseBytes || res.Header.Get("Content-Encoding") != "" {
		res.Body.Close()
		stop()
		cancel()
		return nil, ErrLimit
	}
	// net/http has already transparently decompressed gzip here. The bound is
	// on decompressed bytes, including each SSE response body.
	res.Body = &boundedBody{ReadCloser: &scopedBody{ReadCloser: res.Body, stop: stop, cancel: cancel}, remaining: MaxResponseBytes}
	return res, nil
}

func (h HTTPRemote) connect(ctx context.Context, s Service, secret string) (*sdk.ClientSession, func(), error) {
	client, err := newHTTPClient(s.Endpoint, h.AllowPrivate, nil)
	if err != nil {
		return nil, nil, err
	}
	base := client.Transport
	client.Transport = fixedTransport{base: base, service: s, secret: secret, ctx: ctx}
	client.Timeout = s.Timeout()
	transport := &sdk.StreamableClientTransport{Endpoint: s.Endpoint, HTTPClient: client, MaxRetries: -1, DisableStandaloneSSE: true}
	// Sampling, roots, elicitation and resource handlers are deliberately absent.
	version := h.Version
	if version == "" {
		version = "development"
	}
	c := sdk.NewClient(&sdk.Implementation{Name: "gemsnote-mcp-gateway", Version: version}, &sdk.ClientOptions{Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	session, err := c.Connect(ctx, transport, nil)
	cleanup := func() {
		client.CloseIdleConnections()
		if t, ok := base.(*http.Transport); ok {
			t.CloseIdleConnections()
		}
	}
	if err != nil {
		cleanup()
		return nil, nil, remoteError(ctx, err)
	}
	return session, func() { session.Close(); cleanup() }, nil
}

func discover(ctx context.Context, session *sdk.ClientSession, s Service, secret string) ([]Tool, error) {
	tools := make([]Tool, 0)
	catalogBytes := 2
	names := map[string]bool{}
	cursors := map[string]bool{}
	cursor := ""
	for {
		page, err := session.ListTools(ctx, &sdk.ListToolsParams{Cursor: cursor})
		if err != nil {
			return nil, remoteError(ctx, err)
		}
		for _, t := range page.Tools {
			if t == nil || t.Name == "" || len(t.Name) > 128 || len(t.Description) > 8192 || names[t.Name] {
				return nil, ErrRemote
			}
			names[t.Name] = true
			raw, err := json.Marshal(t.InputSchema)
			if err != nil || len(raw) > 32<<10 {
				return nil, ErrSchema
			}
			if _, err = resolveSchema(raw); err != nil {
				return nil, err
			}
			tools = append(tools, Tool{Name: t.Name, Description: t.Description, InputSchema: raw, SchemaDigest: digest(raw), Risk: "unknown", ServiceID: s.ID, ServiceName: s.Name, Identity: s.Mode})
			encoded, e := json.Marshal(tools[len(tools)-1])
			if e != nil {
				return nil, ErrRemote
			}
			if credentialEcho(encoded, secret) {
				return nil, ErrRemote
			}
			catalogBytes += len(encoded) + 1
			if catalogBytes > MaxResponseBytes {
				return nil, ErrLimit
			}
			if len(tools) > MaxTools {
				return nil, ErrLimit
			}
		}
		if page.NextCursor == "" {
			return tools, nil
		}
		if cursors[page.NextCursor] || len(cursors) >= MaxTools {
			return nil, ErrLimit
		}
		cursors[page.NextCursor] = true
		cursor = page.NextCursor
	}
}

func (h HTTPRemote) Discover(ctx context.Context, s Service, secret string) ([]Tool, error) {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout())
	defer cancel()
	session, close, err := h.connect(ctx, s, secret)
	if err != nil {
		return nil, err
	}
	defer close()
	return discover(ctx, session, s, secret)
}

type noSchemaLoader struct{}

func (noSchemaLoader) Load(string) (any, error) { return nil, ErrSchema }

type compiledSchema struct {
	*jsonschema.Schema
	work int
}

func (s compiledSchema) Validate(value any) error {
	count := 0
	if !boundedJSON(value, 0, &count) || count < 1 || s.work > MaxValidationWork/count {
		return ErrLimit
	}
	return s.Schema.Validate(value)
}

func resolveSchema(raw json.RawMessage) (*compiledSchema, error) {
	work := 0
	if len(raw) > 32<<10 || !safeSchema(raw, &work) {
		return nil, ErrSchema
	}
	object, err := decodeObject(raw)
	if err != nil || object["type"] != "object" {
		return nil, ErrSchema
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	// No external resource or metaschema lookup, including local file URLs.
	compiler.UseLoader(noSchemaLoader{})
	compiler.UseRegexpEngine(boundedRegexp)
	const resource = "https://gemsnote.invalid/mcp-input-schema"
	if err = compiler.AddResource(resource, object); err != nil {
		return nil, ErrSchema
	}
	r, err := compiler.Compile(resource)
	if err != nil {
		return nil, ErrSchema
	}
	return &compiledSchema{Schema: r, work: work}, nil
}

func validateArguments(schema, args json.RawMessage) error {
	if len(args) > 64<<10 {
		return ErrLimit
	}
	object, err := decodeObject(args)
	if err != nil {
		return ErrSchema
	}
	r, err := resolveSchema(schema)
	if err != nil {
		return err
	}
	if err = r.Validate(object); err != nil {
		if errors.Is(err, ErrLimit) {
			return ErrLimit
		}
		return ErrSchema
	}
	return nil
}

func (h HTTPRemote) Call(ctx context.Context, s Service, secret string, tool Tool, args json.RawMessage) (Result, error) {
	ctx, cancel := context.WithTimeout(ctx, s.Timeout())
	defer cancel()
	if err := validateArguments(tool.InputSchema, args); err != nil {
		return Result{}, err
	}
	session, close, err := h.connect(ctx, s, secret)
	if err != nil {
		return Result{}, err
	}
	defer close()
	// Discover within this identity's session and reject schema changes before
	// dispatch. Read-only catalog retries never replay a business tool call.
	tools, err := discover(ctx, session, s, secret)
	if err != nil {
		return Result{}, err
	}
	matched := false
	for _, t := range tools {
		if t.Name == tool.Name && t.SchemaDigest == tool.SchemaDigest {
			matched = true
			break
		}
	}
	if !matched {
		return Result{}, ErrConflict
	}
	if check, ok := ctx.Value(dispatchCheckKey{}).(func(context.Context) error); ok {
		if err := check(ctx); err != nil {
			return Result{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return Result{}, err
	}
	response, err := session.CallTool(ctx, &sdk.CallToolParams{Name: tool.Name, Arguments: args})
	if err != nil || response == nil || response.NeedsInput() {
		return Result{}, remoteError(ctx, err)
	}
	result := Result{IsError: response.IsError}
	var text strings.Builder
	for _, c := range response.Content {
		if t, ok := c.(*sdk.TextContent); ok {
			if text.Len() > 0 {
				text.WriteByte('\n')
			}
			text.WriteString(t.Text)
		}
	}
	result.Text = text.String()
	if response.StructuredContent != nil {
		result.Structured, err = json.Marshal(response.StructuredContent)
		if err != nil {
			return Result{}, ErrRemote
		}
	}
	encoded, err := json.Marshal(result)
	if err != nil || credentialEcho(encoded, secret) {
		return Result{}, ErrRemote
	}
	// The agent-facing result is intentionally smaller than the transport bound.
	if len(result.Text)+len(result.Structured) > 64<<10 {
		result.Truncated = true
		result.Structured = nil
		if len(result.Text) > 60<<10 {
			result.Text = strings.ToValidUTF8(result.Text[:60<<10], "")
		}
		result.Text += "\n[MCP result truncated]"
	}
	return result, nil
}
