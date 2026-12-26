package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPurgeStaleHeliumBrowserCache_OncePerBrowser(t *testing.T) {
	r := httptest.NewRequest("GET", "https://hhlm.amzpremium.com/black-box/products", nil)
	w := httptest.NewRecorder()
	purgeStaleHeliumBrowserCache(w, r)
	if got := w.Header().Get("Clear-Site-Data"); got != `"cache"` {
		t.Fatalf("first visit: Clear-Site-Data=%q", got)
	}
	sc := w.Header().Get("Set-Cookie")
	if !strings.Contains(sc, heliumCachePurgeCookie+"="+heliumCachePurgeVersion) {
		t.Fatalf("marker cookie not set: %q", sc)
	}

	r2 := httptest.NewRequest("GET", "https://hhlm.amzpremium.com/black-box/products", nil)
	r2.AddCookie(&http.Cookie{Name: heliumCachePurgeCookie, Value: heliumCachePurgeVersion})
	w2 := httptest.NewRecorder()
	purgeStaleHeliumBrowserCache(w2, r2)
	if got := w2.Header().Get("Clear-Site-Data"); got != "" {
		t.Fatalf("second visit should not purge again, got %q", got)
	}
}

// Real bundle shape from re-miscellaneous-*.js: the store URL sits in a JSX
// template literal. The rewrite must stop at the closing backtick.
func TestHeliumConnectPageBundleStaysParseable(t *testing.T) {
	id := h10ChromeWebStoreExtID
	cfg := Config{
		TargetURL:       "https://members.helium10.com",
		CDNURL:          "https://members.helium10.com",
		ExtraCDNDomains: []string{"app.helium10.com", "re-cdn.helium10.com", "h10api.pacvue.com", "mrs.helium10.com"},
		PublicHost:      "hhlm.upays.in",
	}
	for _, u := range []string{
		"https://chromewebstore.google.com/detail/helium-10-for-amazon-sell/" + id,
		"https://chromewebstore.google.com/detail/helium-10-for-amazon-sell/" + id + "?hl=en",
		"https://chrome.google.com/webstore/detail/helium-10/" + id + "?hl=en-US",
		"https://chromewebstore.google.com/detail/" + id,
	} {
		in := "c=o(()=>({chromeExtensionPage:D(rT,{href:`" + u + "`,target:`_blank`}),W(Xw,{children:i(`connectPage.recommended.title`)})"
		out := rewriteBody([]byte(in), buildDomainReplacements("https", "hhlm.amzpremium.com", cfg))
		got := string(rewriteH10ChromeStoreURLs(out, "https://hhlm.amzpremium.com"))
		if strings.Contains(got, "ext-install W(") || !strings.Contains(got, "`,target:`_blank`}),W(Xw") {
			t.Errorf("bundle corrupted for %s:\n%s", u, got)
		}
	}
}
