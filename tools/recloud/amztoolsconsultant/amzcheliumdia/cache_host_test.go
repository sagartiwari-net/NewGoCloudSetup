package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"recloud.dev/cdncache"
)

// One process serves several hosts, and cached JS already has the host written
// into it. A file made for one host must never reach another.
func TestCachedScriptStaysOnItsOwnHost(t *testing.T) {
	old := cdncache.Dir
	cdncache.Dir = t.TempDir()
	defer func() { cdncache.Dir = old }()

	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/javascript")
		_, _ = io.WriteString(w, `import("`+upstream.URL+`/assets/next.js")`)
	}))
	defer upstream.Close()

	cfg := Config{TargetURL: upstream.URL, PublicScheme: "https", HomePath: "/black-box/products"}
	for _, host := range []string{"amzcheliumdia.amzpremium.com", "amzcheliumdia.upays.in"} {
		req := httptest.NewRequest(http.MethodGet, "http://"+host+"/assets/app.js", nil)
		req.Header.Set("X-Forwarded-Proto", "https")
		rr := httptest.NewRecorder()
		proxyUpstream(rr, req, cfg, ToolAccount{})
		if body := rr.Body.String(); !strings.Contains(body, "://"+host+"/assets/next.js") {
			t.Fatalf("%s got a script for another host: %s", host, body)
		}
	}
}

// The Helium extension sends ct_session and no other cookie, so the second page
// must not clear the cache again even though nothing else comes back.
func TestBrowserCacheIsClearedOnce(t *testing.T) {
	open := func(token string) string {
		req := httptest.NewRequest(http.MethodGet, "http://amzcheliumdia.upays.in/black-box/products", nil)
		req.AddCookie(&http.Cookie{Name: "ct_session", Value: token})
		rr := httptest.NewRecorder()
		purgeStaleBrowserCache(rr, req)
		return rr.Header().Get("Clear-Site-Data")
	}
	if open("purge-a") != `"cache"` {
		t.Fatal("first page did not clear the browser cache")
	}
	if open("purge-a") != "" {
		t.Fatal("the cache was cleared a second time")
	}
	if open("purge-b") != `"cache"` {
		t.Fatal("a new session did not clear the browser cache")
	}
}
