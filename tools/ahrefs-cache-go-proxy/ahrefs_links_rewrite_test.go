package main

import (
	"net/url"
	"strings"
	"testing"
)

func TestLinksRewrite(t *testing.T) {
	in := `{"link_kind":"External","aggregation":"GroupSimilarLinks","params":{"size":50,"shape":[{"field_name":["Direct",{"field":["a"],"modifier":null}],"alias":null},{"field_name":["Direct",{"field":["b]x"],"modifier":null}],"alias":null}],"offset":0},"z":1}`
	out, ok := tmLinksRewriteInput(in)
	if !ok || !strings.Contains(out, "page_types_api") || !strings.Contains(out, `"offset":0},"z":1}`) {
		t.Fatalf("rewrite failed: %v %s", ok, out)
	}
	if !strings.HasPrefix(out, in[:strings.Index(in, `"offset"`)-len(`]`)-1]) {
		t.Fatalf("prefix changed: %s", out)
	}
	if _, again := tmLinksRewriteInput(out); again {
		t.Fatal("rewrite must be idempotent")
	}
	if _, ok := tmLinksRewriteInput(strings.Replace(in, "External", "Internal", 1)); ok {
		t.Fatal("internal links must not be rewritten")
	}
	raw := "input=" + url.QueryEscape(in) + "&x=1"
	got := tmLinksRewriteQuery(raw)
	if !strings.HasSuffix(got, "&x=1") || got == raw {
		t.Fatalf("query rewrite: %s", got)
	}
	if tmLinksRewriteQuery(got) != got {
		t.Fatal("query rewrite must be idempotent")
	}
}

func TestPaidRewrite(t *testing.T) {
	in := `{"params":{"size":50,"shape":[{"field_name":["Direct",{"field":["KeywordsCompared","MergedKeyword","text"],"modifier":null}],"alias":null}],"offset":0},"args":{"x":1}}`
	out, ok := tmPaidRewriteInput(in)
	if !ok || !strings.Contains(out, "best_position_kind_alt_new") || !strings.HasSuffix(out, `"offset":0},"args":{"x":1}}`) {
		t.Fatalf("paid rewrite failed: %v %s", ok, out)
	}
	if _, again := tmPaidRewriteInput(out); again {
		t.Fatal("paid rewrite must be idempotent")
	}
	if tmRewriteFor("/v4/seGetOrganicKeywords", "input="+url.QueryEscape(in)) != "input="+url.QueryEscape(in) {
		t.Fatal("other paths must not be rewritten")
	}
}

func TestInternalRewrite(t *testing.T) {
	in := `{"linksDir":"backlinks","params":{"size":50,"shape":[{"field_name":["Direct",{"field":["a"],"modifier":null}],"alias":null}],"offset":0}}`
	out, ok := tmInternalRewriteInput(in)
	if !ok || !strings.Contains(out, "page_categories_api") {
		t.Fatalf("internal rewrite failed: %v %s", ok, out)
	}
	if _, again := tmInternalRewriteInput(out); again {
		t.Fatal("must be idempotent")
	}
	if _, ok := tmInternalRewriteInput(strings.Replace(in, "backlinks", "outlinks", 1)); ok {
		t.Fatal("outlinks tab must not be rewritten")
	}
}

func TestLandingRewrite(t *testing.T) {
	in := `{"args":{},"params":{"size":50,"shape":[{"field_name":["Direct",{"field":["TopPagesCompared","MergedPage","url"],"modifier":null}],"alias":null}],"offset":0}}`
	out, ok := tmLandingRewriteInput(in)
	if !ok || !strings.Contains(out, "copies_count") {
		t.Fatalf("landing rewrite failed: %v %s", ok, out)
	}
	if _, again := tmLandingRewriteInput(out); again {
		t.Fatal("must be idempotent")
	}
}
