package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func scopedGet(t *testing.T, url, proxy string, acc ToolAccount) *http.Response {
	t.Helper()
	return visitorGet(t, url, proxy, "visitor", acc)
}

func visitorGet(t *testing.T, url, proxy, session string, acc ToolAccount) *http.Response {
	t.Helper()
	ctx := context.WithValue(context.Background(), proxyContextKey, proxy)
	base := quillbotAccountCookie(acc.Cookie)
	cookie := base
	if acc.ID != 0 {
		scope := newCookieScope(acc, session, base)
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

func TestHiddenFrameDoesNotReload(t *testing.T) {
	req := httptest.NewRequest("GET", "/extension-verify", nil)
	if !quillbotFrameRequest(req) {
		t.Fatal("extension check is a hidden page")
	}
	page := httptest.NewRequest("GET", "/docs/new", nil)
	page.Header.Set("Sec-Fetch-Dest", "document")
	if quillbotFrameRequest(page) {
		t.Fatal("a normal page must keep the retry page")
	}
	page.Header.Set("Sec-Fetch-Dest", "iframe")
	if !quillbotFrameRequest(page) {
		t.Fatal("iframe not recognised")
	}
	f := &framePauses{until: map[frameKey]time.Time{}}
	f.pause(1, "/extension-verify")
	if !f.paused(1, "/extension-verify") || f.paused(2, "/extension-verify") || f.paused(1, "/") {
		t.Fatal("pause must cover only this account and page")
	}
	f.until[frameKey{1, "/extension-verify"}] = time.Now().Add(-time.Second)
	if f.paused(1, "/extension-verify") {
		t.Fatal("pause must end")
	}
	rec := httptest.NewRecorder()
	writeQuillbotBlankFrame(rec)
	if strings.Contains(rec.Body.String(), "<script") {
		t.Fatal("blank frame must not run anything")
	}
}

func TestPassStaysWithItsVisitorAndEndsOnSave(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Got", r.Header.Get("Cookie"))
		if v := r.URL.Query().Get("set"); v != "" {
			w.Header().Set("Set-Cookie", "cf_clearance="+v+"; Path=/")
		}
	}))
	defer srv.Close()
	acc := ToolAccount{ID: 905, Cookie: "sid=e", CookieSavedAt: "1"}
	visitorGet(t, srv.URL+"?set=one", "", "s1", acc)
	if got := visitorGet(t, srv.URL, "", "s1", acc).Header.Get("X-Got"); !strings.Contains(got, "cf_clearance=one") {
		t.Fatalf("visitor lost their own pass: %q", got)
	}
	if got := visitorGet(t, srv.URL, "", "s2", acc).Header.Get("X-Got"); got != "sid=e" {
		t.Fatalf("another visitor got the pass: %q", got)
	}
	acc.CookieSavedAt = "2"
	if got := visitorGet(t, srv.URL, "", "s1", acc).Header.Get("X-Got"); got != "sid=e" {
		t.Fatalf("old pass survived a save in the panel: %q", got)
	}
	localCookieMu.Lock()
	defer localCookieMu.Unlock()
	owner := cookieOwner{905, "s1"}
	if _, ok := localCookieOverlay[owner]; !ok {
		t.Fatal("expected a remembered visitor")
	}
	dropIdleCookies(time.Now().Add(4 * time.Hour))
	if _, ok := localCookieOverlay[owner]; ok {
		t.Fatal("idle visitor was not forgotten")
	}
}
