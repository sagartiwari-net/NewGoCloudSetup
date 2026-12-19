package main

import (
	"strings"
	"testing"
)

func TestRewriteProxiedBodyKeepsDashboardJSOnProxyHost(t *testing.T) {
	in := `const deps=["https://static.semrush.com/unified-dashboard/assets/index-JJVDesPu.js","//static.semrush.com/unified-dashboard/assets/react-CqlEimVe.js"];`
	out := rewriteProxiedBody(in, "smrspro.upays.in", "https://smrspro.upays.in")
	if strings.Contains(out, "static.semrush.com") {
		t.Fatalf("official static host leaked: %s", out)
	}
	if !strings.Contains(out, "https://smrspro.upays.in/static-proxy/unified-dashboard/assets/index-JJVDesPu.js?smv="+cdnRewriteVersion) {
		t.Fatalf("missing cache-busted dashboard js: %s", out)
	}
	if !strings.Contains(out, "//smrspro.upays.in/static-proxy/unified-dashboard/assets/react-CqlEimVe.js?smv="+cdnRewriteVersion) {
		t.Fatalf("missing cache-busted protocol-relative js: %s", out)
	}
	again := rewriteProxiedBody(out, "smrspro.upays.in", "https://smrspro.upays.in")
	if strings.Count(again, "smv="+cdnRewriteVersion) != strings.Count(out, "smv="+cdnRewriteVersion) {
		t.Fatalf("cache buster duplicated: %s", again)
	}
}

func TestRewriteProxiedBodyDoesNotBustJSONURLs(t *testing.T) {
	in := "return fetch(`https://static.semrush.com/siteaudit/i18n/messages_${e}.6983817b.json`).then(e=>e.json())"
	out := rewriteProxiedBody(in, "127.0.0.1:5342", "http://127.0.0.1:5342")
	if strings.Contains(out, ".js?smv=") || strings.Contains(out, "e.js?") {
		t.Fatalf("json url or json() call was treated as javascript: %s", out)
	}
	if !strings.Contains(out, "http://127.0.0.1:5342/static-proxy/siteaudit/i18n/messages_${e}.6983817b.json") {
		t.Fatalf("site audit json url was not kept intact: %s", out)
	}
	if !strings.Contains(out, ".then(e=>e.json())") {
		t.Fatalf("json() call was rewritten: %s", out)
	}
	escaped := rewriteProxiedBody(`path:"https:\/\/static.semrush.com\/siteaudit\/i18n\/messages_en.6983817b.json"`, "127.0.0.1:5342", "http://127.0.0.1:5342")
	if strings.Contains(escaped, `.js?smv=`) || !strings.Contains(escaped, `\/static-proxy\/siteaudit\/i18n\/messages_en.6983817b.json`) {
		t.Fatalf("escaped json url was rewritten as javascript: %s", escaped)
	}
}

func TestRewriteProxiedBodyBustsEscapedStaticJS(t *testing.T) {
	out := rewriteProxiedBody(`path:"https:\/\/static.semrush.com\/unified-dashboard\/assets\/index-JJVDesPu.js"`, "smrspro.upays.in", "https://smrspro.upays.in")
	if strings.Contains(out, "static.semrush.com") {
		t.Fatalf("escaped official host leaked: %s", out)
	}
	if !strings.Contains(out, `\/static-proxy\/unified-dashboard\/assets\/index-JJVDesPu.js?smv=`+cdnRewriteVersion) {
		t.Fatalf("escaped static url was not cache-busted: %s", out)
	}
}

func TestCDNBrowserCacheIsNotImmutable(t *testing.T) {
	got := cdnBrowserCacheControl()
	if strings.Contains(got, "immutable") || strings.Contains(got, "max-age=31536000") {
		t.Fatalf("cdn responses must not stay immutable for a year: %s", got)
	}
	if !strings.Contains(got, "no-cache") {
		t.Fatalf("cdn responses must revalidate: %s", got)
	}
}

func TestUpstreamCDNQueryDropsCacheBuster(t *testing.T) {
	got := upstreamQuery("smv="+cdnRewriteVersion+"&x=1", true)
	if strings.Contains(got, "smv=") {
		t.Fatalf("cache buster forwarded upstream: %s", got)
	}
	if got != "x=1" {
		t.Fatalf("other query params changed: %s", got)
	}
	if upstreamQuery("q=seo", false) != "q=seo" {
		t.Fatal("non-cdn query should stay intact")
	}
}
