package ai

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

var ErrEndpoint = errors.New("aiEndpointNotAllowed")

// Built-in provider hosts are fixed by the application. Operator origins only
// extend this list for custom OpenAI-compatible endpoints.
var BuiltinOrigins = []string{
	"https://api.openai.com", "https://api.anthropic.com",
	"https://generativelanguage.googleapis.com", "https://api.deepseek.com",
	"https://dashscope.aliyuncs.com", "https://api.minimax.io",
	"https://open.bigmodel.cn", "https://opencode.ai", "https://api.cline.bot",
}

// Origins is an exact origin allowlist controlled by the operator, never by
// profile owners. PrivateOrigins is a separate explicit opt-in for local services.
type OutboundPolicy struct {
	Origins        []string
	PrivateOrigins []string
	AllowHTTP      bool
	ModelProxy     *ModelProxy
	// AllowFakeIP permits the proxy's benchmark-range DNS answers for public
	// HTTPS origins. Keep disabled unless a trusted local TUN proxy is in use.
	AllowFakeIP bool
	Lookup      func(context.Context, string) ([]netip.Addr, error)
}

func origin(raw string) (string, *url.URL, error) {
	if len(raw) > 2048 {
		return "", nil, ErrEndpoint
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return "", nil, ErrEndpoint
	}
	if strings.ContainsAny(u.Host, "\\%\r\n") {
		return "", nil, ErrEndpoint
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	return u.Scheme + "://" + net.JoinHostPort(strings.ToLower(u.Hostname()), port), u, nil
}

func containsOrigin(list []string, target string) bool {
	for _, raw := range list {
		normalized, _, err := origin(raw)
		if err == nil && normalized == target {
			return true
		}
	}
	return false
}

func (p OutboundPolicy) Validate(raw string) (*url.URL, bool, error) {
	key, u, err := origin(raw)
	if err != nil {
		return nil, false, err
	}
	private := containsOrigin(p.PrivateOrigins, key)
	if !private && (!containsOrigin(p.Origins, key) && !containsOrigin(BuiltinOrigins, key) || (u.Scheme != "https" && !p.AllowHTTP)) {
		return nil, false, ErrEndpoint
	}
	return u, private, nil
}

func publicAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	if ip.Is6() && !netip.MustParsePrefix("2000::/3").Contains(ip) {
		return false
	}
	// Shared address space and special-use ranges are not public endpoints.
	for _, cidr := range []string{"100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001::/23", "2001:db8::/32", "2002::/16", "3fff::/20"} {
		if netip.MustParsePrefix(cidr).Contains(ip) {
			return false
		}
	}
	return true
}

// CheckPublicHost resolves a proposed host before it is accepted. The
// transport repeats the same address checks immediately before connecting.
func (p OutboundPolicy) CheckPublicHost(ctx context.Context, host, scheme string) error {
	addresses, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
	if err != nil || len(addresses) == 0 {
		return ErrEndpoint
	}
	for _, ip := range addresses {
		if !p.permittedAddress(ip, false, scheme) {
			return ErrEndpoint
		}
	}
	return nil
}

func (p OutboundPolicy) permittedAddress(ip netip.Addr, private bool, scheme string) bool {
	if !ip.IsValid() || ip.Zone() != "" {
		return false
	}
	ip = ip.Unmap()
	if ip.IsLinkLocalUnicast() || ip.IsUnspecified() || ip.IsMulticast() || ip.String() == "100.100.100.200" || ip.String() == "fd00:ec2::254" {
		return false
	}
	if private || publicAddress(ip) {
		return true
	}
	return p.AllowFakeIP && scheme == "https" && netip.MustParsePrefix("198.18.0.0/15").Contains(ip)
}

func (p OutboundPolicy) Client(endpoint string) (*http.Client, error) {
	return p.client(endpoint, false)
}

func (p OutboundPolicy) client(endpoint string, useProxy bool) (*http.Client, error) {
	if useProxy && p.ModelProxy == nil {
		return nil, ErrProxyNotConfigured
	}
	dial := (&net.Dialer{Timeout: modelDialTimeout}).DialContext
	if useProxy {
		dial = p.ModelProxy.dialContext
	}
	u, allowPrivate, err := p.Validate(endpoint)
	if err != nil {
		return nil, err
	}
	port := u.Port()
	if port == "" {
		if u.Scheme == "https" {
			port = "443"
		} else {
			port = "80"
		}
	}
	expected := net.JoinHostPort(u.Hostname(), port)
	// SOCKS5h deliberately delegates DNS to the operator's proxy, only for
	// fixed public provider origins. Custom and private hosts still need
	// checked IPs because the SOCKS tunnel cannot report all DNS answers.
	proxyResolves := useProxy && p.ModelProxy.proxyDNS && !allowPrivate && u.Scheme == "https" &&
		containsOrigin(BuiltinOrigins, "https://"+strings.ToLower(expected))
	lookup := p.Lookup
	if lookup == nil {
		lookup = func(ctx context.Context, host string) ([]netip.Addr, error) {
			return net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		}
	}
	transport := &http.Transport{
		Proxy:               nil, // Never inherit ambient proxies that could bypass DNS checks.
		TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: 60 * time.Second,
		MaxIdleConnsPerHost: 4, IdleConnTimeout: 60 * time.Second,
	}
	transport.DialContext = func(ctx context.Context, network, address string) (net.Conn, error) {
		if address != expected {
			return nil, ErrEndpoint
		}
		if proxyResolves {
			return dial(ctx, network, expected)
		}
		ips, err := lookup(ctx, u.Hostname())
		if err != nil || len(ips) == 0 {
			return nil, ErrEndpoint
		}
		// Check every DNS answer, then connect to the checked literal IP. This
		// prevents DNS rebinding between validation and connection establishment.
		for _, ip := range ips {
			if !p.permittedAddress(ip, allowPrivate, u.Scheme) {
				return nil, ErrEndpoint
			}
		}
		var last error
		for _, ip := range ips {
			conn, err := dial(ctx, network, net.JoinHostPort(ip.Unmap().String(), port))
			if err == nil {
				return conn, nil
			}
			last = err
		}
		return nil, last
	}
	return &http.Client{Transport: transport, Timeout: 3 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return ErrEndpoint }}, nil
}
