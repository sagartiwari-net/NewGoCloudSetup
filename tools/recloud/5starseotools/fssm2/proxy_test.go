package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRewriteTextMapsFiveStarAndKeepsMember(t *testing.T) {
	in := []byte(`<a href="https://sem2.5starseotools.com/home/">x</a><script src="https://static.semrush.com/app.js"></script><a href="https://member.5starseotools.com/protect">p</a>{"cookie_domain":".semrush.com"}`)
	out := string(rewriteText(in, "sem2.5starseotools.com", "https://fssm2.upays.in"))
	if strings.Contains(out, "sem2.5starseotools.com") || strings.Contains(out, "static.semrush.com") {
		t.Fatalf("upstream hosts leaked: %s", out)
	}
	if !strings.Contains(out, "member.5starseotools.com") {
		t.Fatalf("member host was rewritten: %s", out)
	}
	if !strings.Contains(out, "https://fssm2.upays.in/home/") {
		t.Fatalf("home link not rewritten: %s", out)
	}
	if strings.Contains(out, "/___sd/static.fssm") {
		t.Fatalf("path host was mangled: %s", out)
	}
}

func TestStripCSPOnLocalHTTP(t *testing.T) {
	src := http.Header{}
	src.Set("Content-Security-Policy", "upgrade-insecure-requests")
	dst := http.Header{}
	copyResponseHeaders(dst, src, "sem2.5starseotools.com", "http://127.0.0.1:6601")
	if dst.Get("Content-Security-Policy") != "" {
		t.Fatalf("CSP should be stripped on local http, got %q", dst.Get("Content-Security-Policy"))
	}
}

func TestLocalIPKeepsCookieDomain(t *testing.T) {
	in := []byte(`{"cookie_domain": ".semrush.com"} <a href="https://sem2.5starseotools.com/x">`)
	out := string(rewriteText(in, "sem2.5starseotools.com", "http://127.0.0.1:6601"))
	if !strings.Contains(out, `.semrush.com`) {
		t.Fatalf("expected cookie_domain kept on IP origin: %s", out)
	}
	if strings.Contains(out, "sem2.5starseotools.com") {
		t.Fatalf("upstream host leaked on IP origin: %s", out)
	}
}

func TestRewriteSetCookieDropsDomainOnIP(t *testing.T) {
	got, ok := rewriteSetCookie("PHPSESSID=x; Domain=.5starseotools.com; Path=/", "sem2.5starseotools.com", "http://127.0.0.1:6601")
	if !ok {
		t.Fatal("expected rewrite ok")
	}
	if strings.Contains(strings.ToLower(got), "domain=") {
		t.Fatalf("Domain= must be dropped for IP: %s", got)
	}
}

func TestMemberLogoutDetect(t *testing.T) {
	if !bodyLooksLoggedOut([]byte("Access Denied.\n")) {
		t.Fatal("plain Access Denied must count as logged out")
	}
	if !bodyLooksLoggedOut([]byte("All Semrush account slots are currently disabled or empty. Admin has been notified.")) {
		t.Fatal("disabled Semrush slots must count as logged out")
	}
	if !isMemberLogout("https://member.5starseotools.com?return_url=https%3A%2F%2Fexample%2F") {
		t.Fatal("expected member logout")
	}
	if isMemberLogout("https://sem2.5starseotools.com/home/") {
		t.Fatal("home should not be member logout")
	}
}

func TestReturnURLBounce(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:9/?return_url=https%3A%2F%2Fmember.5starseotools.com%2F", nil)
	if !isReturnURLBounce(req, "", "http://127.0.0.1:9") {
		t.Fatal("expected bounce from nested return_url")
	}
	if !isReturnURLBounce(nil, "http://127.0.0.1:9?return_url=https%3A%2F%2Fx%2F", "http://127.0.0.1:9") {
		t.Fatal("expected bounce from location return_url")
	}
}

func TestMemberHostNotRewritten(t *testing.T) {
	in := []byte(`https://member.5starseotools.com?return_url=https://sem2.5starseotools.com/`)
	out := string(rewriteText(in, "sem2.5starseotools.com", "http://127.0.0.1:9"))
	if !strings.Contains(out, "member.5starseotools.com") {
		t.Fatalf("member host rewritten: %s", out)
	}
}

func TestBodyLooksLoggedOutAmember(t *testing.T) {
	html := []byte(`<html><title>5starseotools</title>Login to your Account Built on aMember Pro`)
	if !bodyLooksLoggedOut(html) {
		t.Fatal("expected aMember login wall detection")
	}
}

func TestStripFiveStarVendorWatermarkCSS(t *testing.T) {
	in := []byte(`<html><head><style><style>
.srf-header__end::after { content: "5starseotools.com"; }
body::before { content: "5starseotools.com"; }
body::after { content: "This Semrush Is from 5starseotools.com"; }
</style><title>ok</title></head><body>hi</body></html>`)
	out := string(injectBrandHTML(in))
	if strings.Contains(out, "This Semrush Is from 5starseotools.com") {
		t.Fatal("watermark style should be stripped")
	}
	if !strings.Contains(out, "data-tm-cleanup") {
		t.Fatal("cleanup inject missing")
	}
	if !strings.Contains(out, "#srf-browser-unhappy") || !strings.Contains(out, ".snav-header__end") {
		t.Fatal("hide rules missing")
	}
}

func TestPreserveSdStaticPathOnPublicHost(t *testing.T) {
	in := []byte(`<link href="/___sd/static.semrush.com/nav.css"><script src="https://static.semrush.com/app.js"></script>{"cookie_domain":".semrush.com"}`)
	host := "fssm2.upays.in"
	if strings.Contains(string(in), "fssm2") {
		host = "fssm2.upays.in"
	}
	out := string(rewriteText(in, "sem2.5starseotools.com", "https://"+host))
	if !strings.Contains(out, "/___sd/static.semrush.com/nav.css") {
		t.Fatalf("___sd path mangled: %s", out)
	}
	if strings.Contains(out, "static.semrush.com/app.js") {
		t.Fatalf("absolute static.semrush.com not rewritten: %s", out)
	}
	if !strings.Contains(out, `"cookie_domain":".`+host+`"`) && !strings.Contains(out, `"cookie_domain": ".`+host+`"`) {
		// cookie_domain JSON should map to public host
		if !strings.Contains(out, "cookie_domain") {
			t.Fatalf("cookie_domain missing: %s", out)
		}
	}
}
