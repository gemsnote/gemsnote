package ai

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"golang.org/x/net/proxy"
)

var (
	ErrProxyNotConfigured = errors.New("aiProxyNotConfigured")
	ErrProxyUnavailable   = errors.New("aiProxyUnavailable")
)

const modelDialTimeout = 10 * time.Second

// ModelProxy holds the operator's tunnel dialer. Profiles can select it via
// a boolean and never receive the address or proxy credentials.
type ModelProxy struct {
	dial     func(context.Context, string, string) (net.Conn, error)
	proxyDNS bool
}

func ParseModelProxy(raw string) (*ModelProxy, error) {
	if raw == "" {
		return nil, nil
	}
	if len(raw) > 2048 {
		return nil, ErrProxyNotConfigured
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Path != "" && u.Path != "/") ||
		u.ForceQuery || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(u.Host, "\\%\r\n") {
		return nil, ErrProxyNotConfigured
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "socks5" || u.Scheme == "socks5h" {
			port = "1080"
		}
	}
	numericPort, err := strconv.Atoi(port)
	if err != nil || numericPort < 1 || numericPort > 65535 {
		return nil, ErrProxyNotConfigured
	}
	address := net.JoinHostPort(u.Hostname(), port)
	base := &net.Dialer{Timeout: modelDialTimeout}
	switch u.Scheme {
	case "socks5", "socks5h":
		var auth *proxy.Auth
		if u.User != nil {
			password, _ := u.User.Password()
			if u.User.Username() == "" || password == "" || len(u.User.Username()) > 255 || len(password) > 255 {
				return nil, ErrProxyNotConfigured
			}
			auth = &proxy.Auth{User: u.User.Username(), Password: password}
		}
		dialer, err := proxy.SOCKS5("tcp", address, auth, base)
		contextDialer, ok := dialer.(proxy.ContextDialer)
		if err != nil || !ok {
			return nil, ErrProxyNotConfigured
		}
		return &ModelProxy{dial: contextDialer.DialContext, proxyDNS: u.Scheme == "socks5h"}, nil
	case "http":
		var authorization string
		if u.User != nil {
			password, _ := u.User.Password()
			authorization = "Basic " + base64.StdEncoding.EncodeToString([]byte(u.User.Username()+":"+password))
		}
		return &ModelProxy{dial: func(ctx context.Context, network, target string) (net.Conn, error) {
			return connectHTTPProxy(ctx, base, address, authorization, target)
		}}, nil
	default:
		return nil, ErrProxyNotConfigured
	}
}

func (p *ModelProxy) dialContext(ctx context.Context, network, target string) (net.Conn, error) {
	ctx, cancel := context.WithTimeout(ctx, modelDialTimeout)
	defer cancel()
	conn, err := p.dial(ctx, network, target)
	if err != nil {
		return nil, ErrProxyUnavailable
	}
	return conn, nil
}

type bufferedTunnel struct {
	net.Conn
	reader io.Reader
}

func (t bufferedTunnel) Read(p []byte) (int, error) { return t.reader.Read(p) }

// CONNECT carries a checked literal IP. The outer HTTP transport still owns
// the provider request and verifies the original provider hostname over TLS.
func connectHTTPProxy(ctx context.Context, dialer *net.Dialer, address, authorization, target string) (net.Conn, error) {
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	accepted := false
	defer func() {
		if !accepted {
			conn.Close()
		}
	}()

	request := &http.Request{
		Method: http.MethodConnect,
		URL:    &url.URL{Opaque: target},
		Host:   target,
		Header: make(http.Header),
	}
	if authorization != "" {
		request.Header.Set("Proxy-Authorization", authorization)
	}
	if err := request.Write(conn); err != nil {
		return nil, err
	}
	reader := bufio.NewReader(io.LimitReader(conn, 32<<10))
	response, err := http.ReadResponse(reader, request)
	if err != nil || response.StatusCode != http.StatusOK {
		return nil, ErrProxyUnavailable
	}
	if !stop() {
		return nil, ctx.Err()
	}
	accepted = true
	if reader.Buffered() == 0 {
		return conn, nil
	}
	return bufferedTunnel{Conn: conn, reader: io.MultiReader(io.LimitReader(reader, int64(reader.Buffered())), conn)}, nil
}
