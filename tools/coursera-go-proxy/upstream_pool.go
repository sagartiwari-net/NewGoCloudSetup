package main

import (
	"context"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// roundTripper keeps upstream connections open between requests, separately for
// every proxy: two accounts with different proxies never share a connection.
type roundTripper struct {
	mu    sync.Mutex
	pools map[string]*http.Transport
	dial  func(ctx context.Context, addr string) (*uTLSConn, error)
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

func (rt *roundTripper) pool(key string) *http.Transport {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if t := rt.pools[key]; t != nil {
		return t
	}
	idle := 120 * time.Second
	if key != "" {
		idle = 50 * time.Second // many proxies drop a silent connection after a minute
	}
	t := &http.Transport{
		// A pooled dial can outlive the request that started it, so the proxy comes from the key.
		// HTTP/1.1 only: an h2 ClientHello triggers a Cloudflare challenge.
		DialTLSContext: func(ctx context.Context, _, addr string) (net.Conn, error) {
			return rt.dial(context.WithValue(ctx, proxyContextKey, key), addr)
		},
		MaxIdleConns: 200, MaxIdleConnsPerHost: 32,
		IdleConnTimeout: idle, TLSHandshakeTimeout: 15 * time.Second,
		ResponseHeaderTimeout: 60 * time.Second,
	}
	if rt.pools == nil {
		rt.pools = map[string]*http.Transport{}
	}
	rt.pools[key] = t
	return t
}

func (rt *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	return rt.pool(upstreamProxyKey(req.Context())).RoundTrip(req)
}

func buildChromeHTTPClient() *http.Client {
	return &http.Client{
		Transport: &roundTripper{dial: dialChromeHTTP1},
		// No Timeout here: it also covers the body, and cut off every video after two minutes.
		// Waiting for an answer is limited by ResponseHeaderTimeout.
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
	}
}
