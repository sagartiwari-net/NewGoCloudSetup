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

func TestRewriteUpstreamTextCDN(t *testing.T) {
	in := `fetch("https://static.semrush.com/dba/mf-manifest.json");"\/\/cdn.semrush.com\/x.js"`
	out := rewriteUpstreamText(in, "https://semnew.accesstool.in", "semnew.accesstool.in", "https://smrsrcp.upays.in", "smrsrcp.upays.in")
	if !strings.Contains(out, "https://smrsrcp.upays.in/static-proxy/dba/mf-manifest.json") {
		t.Fatalf("static rewrite missing: %s", out)
	}
	if !strings.Contains(out, `\/smrsrcp.upays.in\/cdn-proxy\/x.js`) {
		t.Fatalf("cdn escaped rewrite missing: %s", out)
	}
	if strings.Contains(out, "static.semrush.com") || strings.Contains(out, "cdn.semrush.com") {
		t.Fatalf("cdn hosts still present: %s", out)
	}
}
