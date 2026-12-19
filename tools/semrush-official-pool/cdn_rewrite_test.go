package main

import (
	"strings"
	"testing"
)

func TestRewriteBodyStringsBustsCachedStaticJS(t *testing.T) {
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

func TestRewriteBodyStringsBustsEscapedStaticJS(t *testing.T) {
	in := `path:"\/static.semrush.com\/unified-dashboard\/assets\/index-JJVDesPu.js"`
	// rewriteBodyStrings replaces the escaped host form used inside bundled JS.
	out := rewriteProxiedBody(`path:"https:\/\/static.semrush.com\/unified-dashboard\/assets\/index-JJVDesPu.js"`, "smrspro.upays.in", "https://smrspro.upays.in")
	if !strings.Contains(out, `\/static-proxy\/unified-dashboard\/assets\/index-JJVDesPu.js?smv=`+cdnRewriteVersion) {
		t.Fatalf("escaped static url was not cache-busted: %s", out)
	}
	_ = in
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

func TestStickySlotChangesOnlyWhenBrowserHasNoSlot(t *testing.T) {
	if id, set := stickySlotToStore(0, 7); !set || id != 7 {
		t.Fatalf("first visit should remember slot, got id=%d set=%v", id, set)
	}
	if _, set := stickySlotToStore(7, 9); set {
		t.Fatal("automatic failover must not move the browser to another Semrush account")
	}
	if _, set := stickySlotToStore(7, 7); set {
		t.Fatal("same slot should not rewrite the cookie")
	}
}
