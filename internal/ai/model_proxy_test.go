package ai

import (
	"bufio"
	"context"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestHTTPModelProxyUsesCheckedIPAndPreservesTLS(t *testing.T) {
	model := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS.ServerName != "example.com" || r.Header.Get("Proxy-Authorization") != "" {
			t.Error("provider received the wrong TLS hostname or proxy credentials")
		}
		io.WriteString(w, "model")
	}))
	defer model.Close()
	target := model.Listener.Addr().String()
	_, port, _ := net.SplitHostPort(target)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodConnect || r.Host != target || r.Header.Get("Proxy-Authorization") != "Basic dXNlcjpwYXNz" {
			t.Errorf("unexpected proxy handshake %s %s", r.Method, r.Host)
			w.WriteHeader(400)
			return
		}
		upstream, err := net.DialTimeout("tcp", target, time.Second)
		if err != nil {
			t.Error(err)
			w.WriteHeader(502)
			return
		}
		defer upstream.Close()
		conn, rw, err := w.(http.Hijacker).Hijack()
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		upstream.SetDeadline(time.Now().Add(5 * time.Second))
		rw.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		rw.Flush()
		go io.Copy(upstream, rw)
		io.Copy(conn, upstream)
	}))
	defer proxy.Close()
	tunnel, err := ParseModelProxy(strings.Replace(proxy.URL, "http://", "http://user:pass@", 1))
	if err != nil {
		t.Fatal(err)
	}
	endpoint := "https://example.com:" + port
	policy := OutboundPolicy{
		PrivateOrigins: []string{endpoint},
		ModelProxy:     tunnel,
		Lookup: func(_ context.Context, host string) ([]netip.Addr, error) {
			if host != "example.com" {
				t.Errorf("unexpected lookup %q", host)
			}
			return []netip.Addr{netip.MustParseAddr("::ffff:127.0.0.1")}, nil
		},
	}
	client, err := policy.client(endpoint, true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	ca := x509.NewCertPool()
	ca.AddCert(model.Certificate())
	client.Transport.(*http.Transport).TLSClientConfig.RootCAs = ca
	response, err := client.Get(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil || string(data) != "model" {
		t.Fatalf("bad model response: %q (%v)", data, err)
	}
}

func TestSOCKS5ModelProxyReceivesLiteralDestination(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	done := make(chan bool, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			done <- false
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		hello := make([]byte, 3)
		_, err = io.ReadFull(conn, hello)
		if err != nil || !slices.Equal(hello, []byte{5, 1, 0}) {
			done <- false
			return
		}
		conn.Write([]byte{5, 0})
		target := make([]byte, 10)
		_, err = io.ReadFull(conn, target)
		if err != nil || !slices.Equal(target, []byte{5, 1, 0, 1, 1, 1, 1, 1, 0, 80}) {
			done <- false
			return
		}
		conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 80})
		req, err := http.ReadRequest(bufio.NewReader(conn))
		if err != nil || req.Host != "model.test" {
			done <- false
			return
		}
		io.WriteString(conn, "HTTP/1.1 200 OK\r\nContent-Length: 2\r\nConnection: close\r\n\r\nOK")
		done <- true
	}()
	tunnel, err := ParseModelProxy("socks5://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	const endpoint = "http://model.test"
	policy := OutboundPolicy{
		PrivateOrigins: []string{endpoint},
		ModelProxy:     tunnel,
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
		},
	}
	client, err := policy.client(endpoint, true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	response, err := client.Get(endpoint)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil || string(body) != "OK" || !<-done {
		t.Fatalf("failed to pass through SOCKS5 fixture: %q (%v)", body, err)
	}
}

func TestModelProxyCannotBypassAddressPolicyOrFallBack(t *testing.T) {
	const endpoint = "https://api.openai.com"
	policy := OutboundPolicy{}
	if _, err := policy.client(endpoint, true); err != ErrProxyNotConfigured {
		t.Fatalf("expected missing proxy error, got %v", err)
	}

	calls := 0
	policy.ModelProxy = &ModelProxy{dial: func(context.Context, string, string) (net.Conn, error) {
		calls++
		return nil, errors.New("fixture error with private proxy credentials")
	}}
	policy.Lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1"), netip.MustParseAddr("127.0.0.1")}, nil
	}
	client, err := policy.client(endpoint, true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	if _, err := client.Get(endpoint); !errors.Is(err, ErrEndpoint) || calls != 0 {
		t.Fatalf("address policy bypassed: proxy calls=%d error=%v", calls, err)
	}

	policy.Lookup = func(context.Context, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("1.1.1.1")}, nil
	}
	enabled := true
	profile := Profile{BaseURL: endpoint, UseProxy: &enabled}
	if _, _, err := modelRequest(context.Background(), policy, profile, "test-key", "/chat/completions", nil); err != ErrProxyUnavailable || calls != 1 {
		t.Fatalf("proxy failure was not preserved: proxy calls=%d error=%v", calls, err)
	}
}

func TestSOCKS5hModelProxySendsBuiltinProviderHostname(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()

	const host = "api.openai.com"
	received := make(chan []byte, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		conn.SetDeadline(time.Now().Add(3 * time.Second))
		hello := make([]byte, 3)
		if _, err := io.ReadFull(conn, hello); err != nil {
			return
		}
		if _, err := conn.Write([]byte{5, 0}); err != nil {
			return
		}
		request := make([]byte, 7+len(host))
		n, _ := io.ReadFull(conn, request)
		received <- request[:n]
		conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 1, 187})
	}()
	proxy, err := ParseModelProxy("socks5h://" + listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	policy := OutboundPolicy{
		ModelProxy: proxy,
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			t.Error("the built-in hostname should be resolved by the proxy")
			return nil, ErrEndpoint
		},
	}
	client, err := policy.client("https://"+host+"/v1", true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	conn, err := client.Transport.(*http.Transport).DialContext(context.Background(), "tcp", host+":443")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	want := append([]byte{5, 1, 0, 3, byte(len(host))}, host...)
	want = append(want, 1, 187)
	if got := <-received; !slices.Equal(got, want) {
		t.Fatalf("SOCKS did not receive the provider hostname: %v", got)
	}
}

func TestSOCKS5hStillChecksCustomAddresses(t *testing.T) {
	const endpoint = "https://model.example"
	dials := 0
	policy := OutboundPolicy{
		Origins: []string{endpoint},
		ModelProxy: &ModelProxy{proxyDNS: true, dial: func(context.Context, string, string) (net.Conn, error) {
			dials++
			return nil, ErrProxyUnavailable
		}},
		Lookup: func(context.Context, string) ([]netip.Addr, error) {
			return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
		},
	}
	client, err := policy.client(endpoint, true)
	if err != nil {
		t.Fatal(err)
	}
	defer client.CloseIdleConnections()
	if _, err := client.Get(endpoint); !errors.Is(err, ErrEndpoint) || dials != 0 {
		t.Fatalf("custom address check failed: %v, dials=%d", err, dials)
	}
}
