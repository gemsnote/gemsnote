package ai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

func TestPublicHTTPSPolicyDoesNotRelaxAIOrigins(t *testing.T) {
	p := OutboundPolicy{AllowPublicHTTPS: true}
	for _, raw := range []string{"https://mcp.example/mcp", "https://other.example:8443/path"} {
		if _, private, err := p.Validate(raw); err != nil || private {
			t.Fatalf("public HTTPS endpoint rejected: %s private=%v err=%v", raw, private, err)
		}
		if _, _, err := (OutboundPolicy{}).Validate(raw); err != ErrEndpoint {
			t.Fatal("default AI policy no longer requires an origin allowlist", raw, err)
		}
	}
	for _, raw := range []string{"http://mcp.example/mcp", "https://secret@mcp.example/mcp", "https://mcp.example/mcp?key=secret", "https://mcp.example/mcp#fragment"} {
		if _, _, err := p.Validate(raw); err != ErrEndpoint {
			t.Fatal("unsafe public endpoint accepted", raw, err)
		}
	}
	p.PrivateOrigins = []string{"http://internal.example:8080"}
	if _, private, err := p.Validate("http://internal.example:8080/mcp"); err != nil || !private {
		t.Fatal("explicit private origin rejected", private, err)
	}
}

func TestPublicHTTPSStillRejectsPrivateAndMixedDNS(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "172.16.0.1", "192.168.1.1", "::1", "::ffff:127.0.0.1", "fd00::1", "169.254.169.254", "100.100.100.200", "fd00:ec2::254", "198.18.0.1", "100.64.0.1"} {
		t.Run(address, func(t *testing.T) {
			for _, mixed := range []bool{false, true} {
				p := OutboundPolicy{AllowPublicHTTPS: true, Lookup: func(context.Context, string) ([]netip.Addr, error) {
					ips := []netip.Addr{netip.MustParseAddr(address)}
					if mixed {
						ips = append([]netip.Addr{netip.MustParseAddr("8.8.8.8")}, ips...)
					}
					return ips, nil
				}}
				client, err := p.Client("https://mcp.example/mcp")
				if err != nil {
					t.Fatal(err)
				}
				// Exercise the actual dial policy without sending a network request.
				transport := client.Transport.(*http.Transport)
				conn, err := transport.DialContext(context.Background(), "tcp", "mcp.example:443")
				if conn != nil {
					conn.Close()
				}
				client.CloseIdleConnections()
				if !errors.Is(err, ErrEndpoint) {
					t.Fatalf("unsafe DNS accepted: mixed=%v err=%v", mixed, err)
				}
			}
		})
	}
}

func TestOutboundRejectsUnapprovedOrigins(t *testing.T) {
	p := OutboundPolicy{Origins: []string{"https://models.example"}}
	for _, raw := range []string{"http://models.example", "https://models.example:444", "https://evil.example", "https://key@models.example", "https://models.example?token=secret", "https://models.example#fragment"} {
		if _, _, err := p.Validate(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
	if _, _, err := p.Validate("https://models.example/v1"); err != nil {
		t.Fatal(err)
	}
}

func TestOutboundRejectsPrivateDNSAndMetadata(t *testing.T) {
	for _, address := range []string{"127.0.0.1", "10.0.0.1", "::1", "::ffff:127.0.0.1", "169.254.169.254", "100.100.100.200"} {
		p := OutboundPolicy{Origins: []string{"https://models.example"}, Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr(address)}, nil
		}}
		client, err := p.Client("https://models.example")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := client.Get("https://models.example"); err == nil {
			t.Fatalf("connected to %s", address)
		}
		client.CloseIdleConnections()
	}
}

func TestTrustedFakeIPModeOnlyForPublicHTTPSOrigins(t *testing.T) {
	fake := netip.MustParseAddr("198.18.0.163")
	for _, test := range []struct {
		name    string
		policy  OutboundPolicy
		private bool
		scheme  string
		want    bool
	}{
		{"default refuses", OutboundPolicy{}, false, "https", false},
		{"public https opt in", OutboundPolicy{AllowFakeIP: true}, false, "https", true},
		{"public http refuses", OutboundPolicy{AllowFakeIP: true}, false, "http", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := test.policy.permittedAddress(fake, test.private, test.scheme); got != test.want {
				t.Fatalf("got %v want %v", got, test.want)
			}
		})
	}
	p := OutboundPolicy{AllowFakeIP: true, Origins: []string{"https://api.deepseek.com"}}
	if _, _, err := p.Validate("https://unlisted.example"); err != ErrEndpoint {
		t.Fatal("fake-IP mode bypassed origin allowlist")
	}
	for _, raw := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "100.100.100.200"} {
		ip, err := netip.ParseAddr(raw)
		if err == nil && p.permittedAddress(ip, false, "https") {
			t.Fatalf("permitted private address %s", raw)
		}
	}
}

func TestPrivateModelRequiresOperatorOptInAndRejectsRedirect(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "http://169.254.169.254", 302) }))
	defer server.Close()
	p := OutboundPolicy{PrivateOrigins: []string{server.URL}}
	client, err := p.Client(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	if _, err := client.Get(server.URL); err == nil {
		t.Fatal("redirect followed")
	}
}
