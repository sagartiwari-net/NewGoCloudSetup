package main

import (
	"strings"
	"testing"
)

func TestResolveSemrushCDN(t *testing.T) {
	host, path, ok := resolveSemrushCDN("/static-proxy/foo/mf-manifest.json")
	if !ok || host != "static.semrush.com" || path != "/foo/mf-manifest.json" {
		t.Fatalf("got host=%q path=%q ok=%v", host, path, ok)
	}
	host, path, ok = resolveSemrushCDN("/cdn-proxy/bar.js")
	if !ok || host != "cdn.semrush.com" || path != "/bar.js" {
		t.Fatalf("cdn got host=%q path=%q ok=%v", host, path, ok)
	}
	if _, _, ok = resolveSemrushCDN("/analytics/overview/"); ok {
		t.Fatal("expected non-cdn path to fail")
	}
}

func TestRewriteUpstreamTextAccesstoolUsesSproxy(t *testing.T) {
	in := `fetch("https://static.semrush.com/remote-integrations/search-bar-v1/mf-manifest.json");"\/\/cdn.semrush.com\/x.js"`
	out := rewriteUpstreamText(in, "https://semnew.accesstool.in", "semnew.accesstool.in", "https://smrsrcp.upays.in", "smrsrcp.upays.in")
	if !strings.Contains(out, "https://smrsrcp.upays.in/__sproxy__/remote-integrations/search-bar-v1/mf-manifest.json") {
		t.Fatalf("expected __sproxy__ rewrite: %s", out)
	}
	if !strings.Contains(out, `\/smrsrcp.upays.in\/__cproxy__\/x.js`) {
		t.Fatalf("expected __cproxy__ rewrite: %s", out)
	}
	if strings.Contains(out, "static.semrush.com") || strings.Contains(out, "/static-proxy/") {
		t.Fatalf("static hosts /static-proxy still present: %s", out)
	}
}

func TestRemapCDNPathForSlot(t *testing.T) {
	got := remapCDNPathForSlot("/static-proxy/remote-integrations/x/mf-manifest.json", "semnew.accesstool.in")
	want := "/__sproxy__/remote-integrations/x/mf-manifest.json"
	if got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	got = remapCDNPathForSlot("/static-proxy/x", "1.semrush.com.in")
	if got != "/static-proxy/x" {
		t.Fatalf("non-accesstool should stay: %s", got)
	}
}

func TestCdnPrefixForUpstream(t *testing.T) {
	if cdnPrefixForUpstream("semnew.accesstool.in") != "/__sproxy__" {
		t.Fatal("accesstool")
	}
	if cdnPrefixForUpstream("2.semrush.com.in") != "/static-proxy" {
		t.Fatal("nox")
	}
}
