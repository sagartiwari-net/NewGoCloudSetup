package main

import (
	"strings"
	"testing"
)

func TestRewriteH10ChromeStoreURLs_StopsAtTemplateLiteral(t *testing.T) {
	id := h10ChromeWebStoreExtID
	// Real Helium bundle shape: store URL inside href:`…` then more JSX.
	in := "chromeExtensionPage:D(rT,{href:`https://chrome.google.com/webstore/detail/helium-10/" + id +
		"?hl=en-US`,target:`_blank`,onClick:()=>n(`chromeExtensionPage`,e),children:i(`connectPage.recommended.links.chromeExtension`)}),fbaTrainingPage:ok"
	out := string(rewriteH10ChromeStoreURLs([]byte(in), "http://localhost:5201"))
	wantPrefix := "chromeExtensionPage:D(rT,{href:`http://localhost:5201/ext-install`,target:`_blank`"
	if !strings.HasPrefix(out, wantPrefix) {
		t.Fatalf("expected URL-only rewrite, got:\n%s", out)
	}
	if !strings.Contains(out, "connectPage.recommended.links.chromeExtension") {
		t.Fatalf("rewriter ate following JS:\n%s", out)
	}
	if !strings.Contains(out, "),fbaTrainingPage:ok") {
		t.Fatalf("missing trailing marker:\n%s", out)
	}
	if strings.Contains(out, "ext-install W(") {
		t.Fatalf("corruption marker present:\n%s", out)
	}
}

func TestRewriteH10ChromeStoreURLs_PlainAndEscaped(t *testing.T) {
	id := h10ChromeWebStoreExtID
	in := "a=https://chromewebstore.google.com/detail/helium-10-for-amazon-sell/" + id +
		" b=https:\\/\\/chrome.google.com\\/webstore\\/detail\\/" + id + "?hl=en"
	out := string(rewriteH10ChromeStoreURLs([]byte(in), "https://hhlm.amzpremium.com"))
	if !strings.Contains(out, "https://hhlm.amzpremium.com/ext-install") {
		t.Fatalf("plain URL not rewritten: %s", out)
	}
	if !strings.Contains(out, `https:\/\/hhlm.amzpremium.com\/ext-install`) {
		t.Fatalf("escaped URL not rewritten: %s", out)
	}
}
