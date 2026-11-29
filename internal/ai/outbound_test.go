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
