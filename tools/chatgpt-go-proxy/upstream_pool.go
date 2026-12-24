package main

import (
	"context"
	"crypto/tls"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/http2"
)

// roundTripper keeps upstream connections open between requests, separately for
// every proxy: two accounts with different proxies never share a connection.
type roundTripper struct {
	mu     sync.Mutex
	pools  map[string]*upstreamPool
	protos map[string]string // host:port -> ALPN protocol the host picked
	dial   func(ctx context.Context, addr string) (*uTLSConn, error)
}

type upstreamPool struct {
	h1 *http.Transport
	h2 *http2.Transport
}

func upstreamProxyKey(ctx context.Context) string {
	if px, _ := ctx.Value(proxyContextKey).(string); strings.TrimSpace(px) != "" {
		return strings.TrimSpace(px)
	}
	if px := getProxy(); px != nil {
		return px.String()
	}
	return ""
}

func (rt *roundTripper) pool(key string) *upstreamPool {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if p := rt.pools[key]; p != nil {
		return p
	}
	// A pooled dial can outlive the request that started it, so the proxy comes from the key.
	dial := func(ctx context.Context, addr string) (net.Conn, error) {
		return rt.dial(context.WithValue(ctx, proxyContextKey, key), addr)
	}
	p := &upstreamPool{
		h1: &http.Transport{
			DialTLSContext: func(ctx context.Context, _, addr string) (net.Conn, error) { return dial(ctx, addr) },
			MaxIdleConns:   100, MaxIdleConnsPerHost: 10,
			IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 20 * time.Second,
		},
		h2: &http2.Transport{
			DialTLSContext: func(ctx context.Context, _, addr string, _ *tls.Config) (net.Conn, error) { return dial(ctx, addr) },
			// Drop a connection that died silently instead of letting requests hang on it.
			ReadIdleTimeout: 30 * time.Second, PingTimeout: 10 * time.Second,
			IdleConnTimeout: 90 * time.Second,
		},
	}
	if rt.pools == nil {
		rt.pools = map[string]*upstreamPool{}
	}
	rt.pools[key] = p
	return p
}

func (rt *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	addr := req.URL.Host
	if !strings.Contains(addr, ":") {
		if req.URL.Scheme == "https" {
			addr += ":443"
		} else {
			addr += ":80"
		}
	}
	key := upstreamProxyKey(req.Context())
	rt.mu.Lock()
	proto, known := rt.protos[addr]
	rt.mu.Unlock()
	if !known {
		// Ask once which protocol this host speaks. Do NOT call http2.Transport.NewClientConn
		// here (panics on golang.org/x/net@v0.55+ when wrap t1 is nil).
		conn, err := rt.dial(context.WithValue(req.Context(), proxyContextKey, key), addr)
		if err != nil {
			return nil, err
		}
		proto = conn.ConnectionState().NegotiatedProtocol
		_ = conn.Close()
		rt.mu.Lock()
		if rt.protos == nil {
			rt.protos = map[string]string{}
		}
		rt.protos[addr] = proto
		rt.mu.Unlock()
	}
	p := rt.pool(key)
	var resp *http.Response
	var err error
	if proto == "h2" {
		resp, err = p.h2.RoundTrip(req)
	} else {
		resp, err = p.h1.RoundTrip(req)
	}
	if err != nil && req.Context().Err() == nil {
		// The host may have changed its protocol. The next request asks again.
		rt.mu.Lock()
		delete(rt.protos, addr)
		rt.mu.Unlock()
	}
	return resp, err
}

func buildChromeHTTPClient() *http.Client {
	return &http.Client{
		Transport:     &roundTripper{dial: dialChrome},
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
	}
}
