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
