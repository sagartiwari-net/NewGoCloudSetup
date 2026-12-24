package main

import (
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	utls "github.com/refraction-networking/utls"
)

func TestSessionCheckAsksRarely(t *testing.T) {
	var asked atomic.Int32
	var dead atomic.Bool
	was := panelProbe
	panelProbe = func(Config, ToolAccount) (bool, string) {
		asked.Add(1)
		time.Sleep(20 * time.Millisecond)
		if dead.Load() {
			return false, "logged_out"
		}
		return true, "ok"
	}
	defer func() { panelProbe = was }()
	acc := ToolAccount{ID: int(time.Now().UnixNano()), Cookie: "a=1"} // answers are kept between runs
	want := func(label string, n int32) {
		t.Helper()
		if got := asked.Load(); got != n {
			t.Fatalf("%s: asked %d times, want %d", label, got, n)
		}
	}
	age := func(d time.Duration) {
		c := sessionCheckFor(acc)
		c.state.Lock()
		c.at = time.Now().Add(-d)
		c.state.Unlock()
	}
	var wg sync.WaitGroup
	for range 40 {
		wg.Go(func() {
			if ok, _ := sessionAlive(Config{}, acc); !ok {
				t.Error("live account refused")
			}
		})
	}
	wg.Wait()
	want("one page load", 1)

	// Older answer: used at once, renewed once in the background.
	dead.Store(true)
	age(2 * time.Minute)
	for range 10 {
		if ok, _ := sessionAlive(Config{}, acc); !ok {
			t.Fatal("a request waited for the renewal")
		}
	}
	time.Sleep(80 * time.Millisecond)
	want("renewal", 2)
	if ok, _ := sessionAlive(Config{}, acc); ok {
		t.Fatal("the logout was not noticed")
	}
	want("logged out, just asked", 2)

	// A repaired cookie works at once.
	dead.Store(false)
	acc.Cookie = "a=2"
	if ok, _ := sessionAlive(Config{}, acc); !ok {
		t.Fatal("new cookie still refused")
	}
	want("new cookie", 3)
	age(10 * time.Minute)
	dead.Store(true)
	if ok, _ := sessionAlive(Config{}, acc); ok {
		t.Fatal("a very old answer was used")
	}
	want("very old", 4)
	sessionAliveWithin(Config{}, acc, 0)
	want("forced", 5)
}

func TestSwitchNeedsProof(t *testing.T) {
	for reason, want := range map[string]bool{
		"api_auth:Forbidden": true, "api_auth:Unauthorized": true, "html_failover:client_login_wall": true,
		"logout: watchdog": true, "html_failover:session_probe:logged_out": false,
		"html_failover:panel_login_wall": false, "upstream_connection_error": false,
	} {
		if switchNeedsProof(reason) != want {
			t.Errorf("%s: want %v", reason, want)
		}
	}
}

func TestUpstreamConnectionsAreReusedPerProxy(t *testing.T) {
	for _, h2 := range []bool{true, false} {
		server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, r.Proto) }))
		server.EnableHTTP2 = h2
		if !h2 {
			server.TLS = &tls.Config{NextProtos: []string{"http/1.1"}}
		}
		server.StartTLS()
		var mu sync.Mutex
		dials := map[string]int{}
		rt := &roundTripper{dial: func(ctx context.Context, addr string) (*uTLSConn, error) {
			px, _ := ctx.Value(proxyContextKey).(string)
			mu.Lock()
			dials[px]++
			mu.Unlock()
			raw, err := net.Dial("tcp", addr)
			if err != nil {
				return nil, err
			}
			c := utls.UClient(raw, &utls.Config{InsecureSkipVerify: true, NextProtos: []string{"h2", "http/1.1"}}, utls.HelloGolang)
			return &uTLSConn{c}, c.HandshakeContext(ctx)
		}}
		get := func(proxy string) {
			t.Helper()
			ctx, cancel := context.WithCancel(context.WithValue(context.Background(), proxyContextKey, proxy))
			defer cancel()
			req, _ := http.NewRequestWithContext(ctx, http.MethodGet, server.URL, nil)
			resp, err := rt.RoundTrip(req)
			if err != nil {
				t.Fatal(err)
			}
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if (string(body) == "HTTP/2.0") != h2 {
				t.Fatalf("protocol %s", body)
			}
		}
		for range 20 {
			get("proxy-a")
		}
		for range 5 {
			get("proxy-b")
		}
		// proxy-a: one to learn the protocol, one that is kept.
		if dials["proxy-a"] != 2 || dials["proxy-b"] != 1 {
			t.Fatalf("h2=%v dials %v", h2, dials)
		}
		server.Close()
	}
}
