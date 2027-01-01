package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type fakeJungle func(*http.Request) (*http.Response, error)

func (f fakeJungle) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Three websites share this port. Each must get scripts and pages that call its own
// address, whichever website opened the tool first.
func TestEachWebsiteGetsItsOwnAddress(t *testing.T) {
	dir := t.TempDir()
	t.Chdir(dir)
	os.WriteFile("cookie.txt", []byte("auth_token=test"), 0o600)
	os.WriteFile("config.json", []byte(`{"bypass_auth":true,"target_url":"https://members.junglescout.com",
		"cdn_url":"https://members.junglescout.com","public_host":"jngl.owner.test","public_scheme":"https",
		"extra_cdn_domains":["api.junglescout.com"]}`), 0o600)
	t.Setenv("CONFIG_FILE", "config.json")
	configModTime = time.Time{}
	oldTransport := httpClient.Transport
	defer func() { httpClient.Transport = oldTransport; configModTime = time.Time{} }()

	upstream := 0
	httpClient.Transport = fakeJungle(func(r *http.Request) (*http.Response, error) {
		ct, body := "text/html", `<html><head><script src="/static/js/main~a1.b2.js"></script></head></html>`
		if strings.HasPrefix(r.URL.Path, "/static/") {
			upstream++
			ct, body = "application/javascript", `const r=()=>"https://api.junglescout.com";d.u=function(e){return"static/js/"+e+".chunk.js"}`
		}
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {ct}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})
	get := func(host, path string) string {
		r := httptest.NewRequest("GET", "https://"+host+path, nil)
		w := httptest.NewRecorder()
		proxyHandler(w, r)
		return w.Body.String()
	}

	sites := []string{"jngl.first.test", "jngl.second.test", "jngl.owner.test"}
	for round := 1; round <= 2; round++ {
		for _, site := range sites {
			want := `const r=()=>"https://` + site + `/extra-cdn-0";d.u=function(e){return"static/js/"+e+".chunk.js?site=` + site + `"}`
			if got := get(site, "/static/js/main~a1.b2.js"); got != want {
				t.Errorf("round %d, %s: got %s", round, site, got)
			}
		}
	}
	if upstream != len(sites) {
		t.Errorf("the second round should come from the cache, upstream was asked %d times", upstream)
	}
	page := get("jngl.second.test", "/")
	if !strings.Contains(page, `src="/static/js/main~a1.b2.js?site=jngl.second.test"`) {
		t.Error("page still points at the script address browsers have saved")
	}
	if out := os.Getenv("PAGE_OUT"); out != "" {
		os.WriteFile(out, []byte(page), 0o600)
	}
}
