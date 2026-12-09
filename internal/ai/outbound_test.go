package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"testing"
)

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

func TestBuiltinProviderOriginsDoNotRequireOperatorConfiguration(t *testing.T) {
	p := OutboundPolicy{}
	for _, raw := range BuiltinOrigins {
		if _, _, err := p.Validate(raw + "/v1"); err != nil {
			t.Fatalf("built-in %s: %v", raw, err)
		}
	}
	for _, raw := range []string{"https://unknown.example/v1", "http://api.openai.com/v1", "https://api.openai.com:444/v1"} {
		if _, _, err := p.Validate(raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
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
