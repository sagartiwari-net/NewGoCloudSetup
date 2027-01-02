package main

import "testing"

func TestRewrittenCSSStaysOnItsWebsite(t *testing.T) {
	const path = "/static/site.css?v=1"
	putStaticCached("GET", hostStaticPath("owner.example", path), 200, "text/css", "", []byte("url(https://owner.example/a.woff)"))
	if ent := getStaticCachedForHost("reseller.example", "GET", path); ent != nil {
		t.Fatalf("reseller got the owner's file: %s", ent.body)
	}
	if ent := getStaticCachedForHost("owner.example", "GET", path); ent == nil {
		t.Fatal("owner's own copy was not cached")
	}
	putStaticCached("GET", "/static/a.js", 200, "text/javascript", "", []byte("x"))
	if getStaticCachedForHost("reseller.example", "GET", "/static/a.js") == nil {
		t.Fatal("unchanged files should still be shared")
	}
}
