package main

import (
	"bytes"
	"context"
	"crypto/tls"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	utls "github.com/refraction-networking/utls"
)

func TestStaticRequestKey(t *testing.T) {
	key := func(url, host string, cfg Config) string {
		return staticRequestKey(httptest.NewRequest("GET", url, nil), host, cfg)
	}
	none := Config{}
	if key("/a.png?w=100", "a", none) == key("/a.png?w=900", "a", none) {
		t.Error("two sizes of an image share a file")
	}
	if key("/a.css", "one.test", none) == key("/a.css", "two.test", none) {
		t.Error("a stylesheet with another website's domain is shared")
	}
	if key("/a.js", "one.test", none) != key("/a.js", "two.test", none) {
		t.Error("a script is downloaded again for every website")
	}
	changed := Config{}
	changed.Replacements = append(changed.Replacements, struct {
		Search  string `json:"search"`
		Replace string `json:"replace"`
	}{"x", "y"})
	if key("/a.js", "a", none) == key("/a.js", "a", changed) {
		t.Error("changed replacements keep the old script")
	}
	for _, u := range []string{"/a.js", "/a.js?v=1", "/a.css", "/a.png"} {
		if !isCacheableStaticPath(key(u, "a", none)) {
			t.Errorf("%s is no longer cacheable", u)
		}
	}
	for p, want := range map[string]bool{
		"/x/en.app.e145a34db18b624ce1b4.js": true, "/7.116.0/bundle.min.js": true,
		"/web-res/js/dependencies.js": false, "/facade.js": false, "/x.e145a34db18b624ce1b4.css": false,
	} {
		if isVersionedScript(p) != want {
			t.Errorf("%s: versioned should be %v", p, want)
		}
	}
}

func TestScriptIsStoredAndServed(t *testing.T) {
	old, _ := os.Getwd()
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer os.Chdir(old)
	body := bytes.Repeat([]byte("var a=1;"), 5000)
	const url = "/extra-cdn-4/en.app.e145a34db18b624ce1b4.js"
	first := httptest.NewRequest("GET", url, nil)
	first.Header.Set("Accept-Encoding", "gzip, br")
	key := staticRequestKey(first, "a", Config{})
	w := httptest.NewRecorder()
	w.Header().Set("ETag", "original")
	writeScript(w, first, key, "application/javascript", body)
	if w.Header().Get("Content-Encoding") != "gzip" || w.Body.Len() > len(body)/4 || w.Header().Get("ETag") != "" {
		t.Fatalf("first answer: %v, %d bytes", w.Header(), w.Body.Len())
	}
	if w.Header().Get("Cache-Control") != scriptBrowserCache {
		t.Fatal("browser cache header", w.Header().Get("Cache-Control"))
	}
	staticAssetCache.Clear() // a restart: only the disk is left
	ent := getStaticCached("GET", key)
	if ent == nil {
		t.Fatal("not on disk")
	}
	w = httptest.NewRecorder() // a client without gzip
	serveStaticCached(w, httptest.NewRequest("GET", url, nil), ent)
	if w.Header().Get("Content-Encoding") != "" || !bytes.Equal(w.Body.Bytes(), body) {
		t.Fatal("plain client got the wrong bytes")
	}

	plain := httptest.NewRequest("GET", "/facade.js", nil)
	w = httptest.NewRecorder()
	writeScript(w, plain, staticRequestKey(plain, "a", Config{}), "application/javascript", body)
	if !strings.Contains(w.Header().Get("Cache-Control"), "no-store") || getStaticCached("GET", staticRequestKey(plain, "a", Config{})) != nil {
		t.Fatal("a script without a version was stored")
	}
}

func TestUpstreamConnectionsAreReusedPerProxy(t *testing.T) {
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "ok") }))
	server.TLS = &tls.Config{NextProtos: []string{"http/1.1"}}
	server.StartTLS()
	defer server.Close()
	dials := map[string]int{}
	rt := &roundTripper{dial: func(ctx context.Context, addr string) (*uTLSConn, error) {
		px, _ := ctx.Value(proxyContextKey).(string)
		dials[px]++
		raw, err := net.Dial("tcp", addr)
		if err != nil {
			return nil, err
		}
		c := utls.UClient(raw, &utls.Config{InsecureSkipVerify: true}, utls.HelloGolang)
		return &uTLSConn{c}, c.HandshakeContext(ctx)
	}}
	for i := range 20 {
		proxy := []string{"proxy-a", "proxy-b"}[i%2]
		req, _ := http.NewRequestWithContext(context.WithValue(context.Background(), proxyContextKey, proxy), "GET", server.URL, nil)
		resp, err := rt.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
	}
	if dials["proxy-a"] != 1 || dials["proxy-b"] != 1 {
		t.Fatalf("dials %v", dials)
	}
}

func TestImageProxyKeepsTwoDigitHosts(t *testing.T) {
	cfg := Config{Port: "4701"}
	for i := range 13 {
		cfg.ExtraCDNDomains = append(cfg.ExtraCDNDomains, "https://cdn"+strings.Repeat("x", i)+".test")
	}
	for _, i := range []string{"1", "10", "12"} {
		n := map[string]int{"1": 1, "10": 10, "12": 12}[i]
		want := "imageproxy/" + cfg.ExtraCDNDomains[n] + "/images/a.png"
		for _, base := range []string{"https://tool.test", "http://127.0.0.1:4701"} {
			got := string(fixCourseraImageProxyURLs([]byte("imageproxy/"+base+"/extra-cdn-"+i+"/images/a.png"), cfg, "https://tool.test"))
			if got != want {
				t.Errorf("page: got %s, want %s", got, want)
			}
			got = restoreImageProxyRequestPath("/api/utilities/v1/imageproxy/"+base+"/extra-cdn-"+i+"/images/a.png", cfg, "https://tool.test")
			if got != "/api/utilities/v1/"+want {
				t.Errorf("request: got %s, want %s", got, want)
			}
		}
	}
}
