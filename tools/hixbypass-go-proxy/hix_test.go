package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func TestPageBlocked(t *testing.T) {
	for _, p := range []string{"/app/account", "/app/account/billing", "/de/app/history", "/pricing", "/fr/pricing", "/sign-in", "/tw/sign-up",
		"/_next/data/v1/en/app/account.json", "/_next/data/v1/pricing.json", "/api/auth/signout", "/api/auth/callback/credentials", "/api/auth/signin/google", "/api/other"} {
		if !pageBlocked(p) {
			t.Errorf("%s should be blocked", p)
		}
	}
	for _, p := range []string{"/", "/de", "/ai-detector", "/humanize-ai", "/_next/data/v1/en/ai-detector.json", "/api/auth/session", "/api/auth/csrf",
		"/api/trpc/byPass.generate", "/api/upload", "/api/upload/sign", "/pricing-guide", "/deals"} {
		if pageBlocked(p) {
			t.Errorf("%s should be open", p)
		}
	}
}

func TestAccountCookieHeader(t *testing.T) {
	want := "__Secure-next-auth.session-token=aa.bb; user_group=1"
	for _, raw := range []string{
		`[{"name":"_ga","value":"x"},{"name":"__Secure-next-auth.session-token","value":"aa.bb"},{"name":"user_group","value":"1"},{"name":"bad","value":"a;b=c"}]`,
		`{"cookies":[{"name":"__Secure-next-auth.session-token","value":"aa.bb"},{"name":"user_group","value":"1"}]}`,
		"__Secure-next-auth.session-token=aa.bb; _ga=x; user_group=1",
	} {
		if got := accountCookieHeader(raw); got != want {
			t.Errorf("got %q", got)
		}
	}
}

func TestWordsChargedOnlyWhenAccepted(t *testing.T) {
	procs := []string{"byPass.generate", "event.tracking", "byPass.check"}
	r := httptest.NewRequest(http.MethodPost, "/api/trpc/x?batch=1", nil)
	body := []byte(`{"0":{"json":{"text":"one two three"}},"1":{"json":{"text":"not billed"}},"2":{"json":{"text":"four five"}}}`)
	if n := billableWords(procs, r, body); n != 5 {
		t.Fatalf("billable %d", n)
	}
	ok := `{"result":{"data":{"json":{"taskId":"1"}}}}`
	for answer, want := range map[string]int{
		`[` + ok + `,` + ok + `,` + ok + `]`:                                               5,
		`[{"result":{"data":{"json":{"verificationCode":"need"}}}},` + ok + `,` + ok + `]`: 2,
		`[{"error":{"json":{"message":"user unauthorized"}}},` + ok + `,` + ok + `]`:       2,
		`not json`: 0,
	} {
		if n := chargedWords(procs, r, body, []byte(answer)); n != want {
			t.Errorf("%s: charged %d want %d", answer, n, want)
		}
	}
	single := httptest.NewRequest(http.MethodPost, "/api/trpc/byPass.generate", nil)
	if n := billableWords(procs[:1], single, []byte(`{"json":{"text":"a b"}}`)); n != 2 {
		t.Errorf("single call: %d", n)
	}
}

func TestSharedAccountIsHidden(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/trpc/x?batch=1", nil)
	out := string(hideAccount(hideSharedHistory([]string{"user.find", "byPass.historyList"}, r,
		[]byte(`[{"result":{"data":{"json":{"email":"owner@example.com","id":4}}}},{"result":{"data":{"json":{"list":[{"input":"private text"}],"count":1}}}}]`))))
	if strings.Contains(out, "owner@") || strings.Contains(out, "private text") || !strings.Contains(out, `"id":4`) {
		t.Errorf("got %s", out)
	}
	one := httptest.NewRequest(http.MethodGet, "/api/trpc/byPass.historyList", nil)
	if s := string(hideSharedHistory([]string{"byPass.historyList"}, one, []byte(`{"x":"private text"}`))); strings.Contains(s, "private") {
		t.Errorf("got %s", s)
	}
	if blockedMutation([]string{"byPass.generate", "user.modifyPassword"}) != "user.modifyPassword" || blockedMutation([]string{"byPass.retrieval"}) != "" {
		t.Error("mutation rule")
	}
}

func TestSessionLoggedIn(t *testing.T) {
	if sessionLoggedIn([]byte(`{}`)) || sessionLoggedIn([]byte(`{"user":{"id":"1"},"type":0}`)) || !sessionLoggedIn([]byte(`{"user":{"email":"a@b.c"}}`)) {
		t.Error("login detection")
	}
}

func TestProxyKeepsCookieOnServer(t *testing.T) {
	var gotCookie, gotOrigin string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotCookie, gotOrigin = r.Header.Get("Cookie"), r.Header.Get("Origin")
		w.Header().Add("Set-Cookie", "__Secure-next-auth.session-token=renewed")
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<html><head></head><a href="http://` + r.Host + `/x">x</a></html>`))
	}))
	defer up.Close()
	file := t.TempDir() + "/c"
	if err := os.WriteFile(file, []byte("a=account"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfgMu.Lock()
	old := cfg
	cfg = Config{TargetURL: up.URL, CDNURL: "https://cdn.hixbypass.com", PublicHost: "hixb.localhost:6612", PublicScheme: "http", CookieFile: file, HomePath: "/", BypassAuth: true}
	cfgMu.Unlock()
	defer func() { cfgMu.Lock(); cfg = old; cfgMu.Unlock() }()
	r := httptest.NewRequest(http.MethodPost, "http://hixb.localhost:6612/", strings.NewReader("{}"))
	r.Header.Set("Cookie", "ct_session=secret")
	r.Header.Set("Origin", "http://hixb.localhost:6612")
	w := httptest.NewRecorder()
	proxyHandler(w, r)
	if gotCookie != "a=account" || gotOrigin != up.URL {
		t.Errorf("upstream got cookie=%q origin=%q", gotCookie, gotOrigin)
	}
	if w.Header().Get("Set-Cookie") != "" {
		t.Error("the account's cookie reached the browser")
	}
	if !strings.Contains(w.Body.String(), `href="http://hixb.localhost:6612/x"`) {
		t.Errorf("links not rewritten: %s", w.Body.String())
	}
}

func TestOwnerNameIsHidden(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/api/trpc/x?batch=1", nil)
	out := string(hideOwnerNames([]string{"user.find", "product.getProductsList"}, r,
		[]byte(`[{"result":{"data":{"json":{"name":"Real Person","firstName":"Real"}}}},{"result":{"data":{"json":[{"name":"Plan A"}]}}}]`)))
	if strings.Contains(out, "Real") || !strings.Contains(out, "Plan A") {
		t.Errorf("got %s", out)
	}
	if !strings.Contains(hixScriptPolicy, " https://recaptcha.net/") {
		t.Error("the site's captcha script must be allowed to load")
	}
}
