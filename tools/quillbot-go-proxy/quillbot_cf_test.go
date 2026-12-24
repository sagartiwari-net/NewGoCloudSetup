package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func scopedGet(t *testing.T, url, proxy string, acc ToolAccount) *http.Response {
	t.Helper()
	ctx := context.WithValue(context.Background(), proxyContextKey, proxy)
	base := quillbotAccountCookie(acc.Cookie)
	cookie := base
	if acc.ID != 0 {
		scope := newCookieScope(acc, base)
		cookie = applyLocalCookieOverlay(scope, base)
		ctx = withCookieScope(ctx, scope)
	}
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	resp, err := doUpstreamWith429Retry(req, cookie)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	return resp
}

func TestCloudflareCookiesStayWithTheirAccount(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Got", r.Header.Get("Cookie"))
		if v := r.URL.Query().Get("set"); v != "" {
			w.Header().Set("Set-Cookie", "__cf_bm="+v+"; Path=/")
		}
	}))
	defer srv.Close()
	a := ToolAccount{ID: 901, Cookie: "sid=a", Proxy: "http://a:1"}
	b := ToolAccount{ID: 902, Cookie: "sid=b", Proxy: "http://b:1"}
	scopedGet(t, srv.URL+"?set=forA", "", a)
	scopedGet(t, srv.URL+"?set=static", "", ToolAccount{})
	if got := scopedGet(t, srv.URL, "", a).Header.Get("X-Got"); !strings.Contains(got, "__cf_bm=forA") {
		t.Fatalf("account A lost its cookie: %q", got)
	}
	if got := scopedGet(t, srv.URL, "", b).Header.Get("X-Got"); got != "sid=b" {
		t.Fatalf("account B got another account's cookie: %q", got)
	}
	a.Proxy = "http://new:1"
	if got := scopedGet(t, srv.URL, "", a).Header.Get("X-Got"); got != "sid=a" {
		t.Fatalf("cookie of the old address reused: %q", got)
	}
}

func TestChallengeIsNotRetried(t *testing.T) {
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		w.Header().Set("Cf-Mitigated", "challenge")
		w.WriteHeader(429)
	}))
	defer srv.Close()
	if resp := scopedGet(t, srv.URL, "", ToolAccount{ID: 903, Cookie: "sid=c"}); resp.StatusCode != 429 || hits != 1 {
		t.Fatalf("status=%d hits=%d", resp.StatusCode, hits)
	}
}

func TestConnectionsAreNotSharedAcrossProxies(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Conn", r.RemoteAddr)
	}))
	defer srv.Close()
	acc := ToolAccount{ID: 904, Cookie: "sid=d"}
	one := scopedGet(t, srv.URL, "http://p1:1", acc).Header.Get("X-Conn")
	two := scopedGet(t, srv.URL, "http://p2:1", acc).Header.Get("X-Conn")
	again := scopedGet(t, srv.URL, "http://p1:1", acc).Header.Get("X-Conn")
	if one == two {
		t.Fatal("two proxies shared one connection")
	}
	if one != again {
		t.Fatal("same proxy should reuse its connection")
	}
}

func TestFirebaseDumpIsNotSentAsCookie(t *testing.T) {
	const idb = `"indexedDB":{"firebaseLocalStorageDb":{"x":"https://p/a=s96-c; token=1"}}`
	if got := quillbotAccountCookie(`{` + idb + `}`); got != "" {
		t.Fatalf("dump leaked into the cookie: %q", got)
	}
	if got := quillbotAccountCookie(`{"cookies":[{"name":"sid","value":"1","domain":".quillbot.com"}],` + idb + `}`); got != "sid=1" {
		t.Fatalf("list = %q", got)
	}
	if got := quillbotAccountCookie(`{"cookies":"sid=1; x=2",` + idb + `}`); got != "sid=1; x=2" {
		t.Fatalf("header = %q", got)
	}
	if got := quillbotAccountCookie("sid=1"); got != "sid=1" {
		t.Fatalf("plain = %q", got)
	}
}

func TestRetryPageSlowsDownAndStops(t *testing.T) {
	rec := httptest.NewRecorder()
	writeQuillbotRetryPage(rec)
	body := rec.Body.String()
	if strings.Contains(body, "http-equiv") || rec.Header().Get("Retry-After") != "" || !strings.Contains(body, "Try again") {
		t.Fatal("retry page must not reload on a fixed timer")
	}
}
