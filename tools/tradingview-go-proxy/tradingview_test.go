package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestTradingViewUpstream(t *testing.T) {
	for in, want := range map[string]string{
		"/chart/": "www.tradingview.com/chart/",
		"/ext-host/scanner.tradingview.com/a%2Fb": "scanner.tradingview.com/a%2Fb",
		"/ext-host/data.tradingview.com":          "data.tradingview.com/",
		"/ext-host/evil.com/x":                    "",
		"/ext-host/eviltradingview.com/x":         "",
		"/ext-host/a@b.tradingview.com/x":         "",
		"/ext-host/evil.com%2F.tradingview.com/x": "",
	} {
		host, path, ok := tradingViewUpstream(in)
		if got := host + path; got != want || ok != (want != "") {
			t.Errorf("%s: got %q ok=%v, want %q", in, got, ok, want)
		}
	}
}

func TestTradingViewLocation(t *testing.T) {
	for in, want := range map[string]string{
		"https://in.tradingview.com/chart/?a=1": "https://x.in/chart/?a=1",
		"https://scanner.tradingview.com/s":     "https://x.in/ext-host/scanner.tradingview.com/s",
		"/my/":                                  "/my/",
		"https://example.com/tradingview.com":   "https://example.com/tradingview.com",
	} {
		if got := tradingViewLocation(in, "https://x.in"); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
}

func TestPrepareTradingViewHTML(t *testing.T) {
	got := string(prepareTradingViewHTML([]byte(`"https://www.tradingview.com/a" "https:\/\/in.tradingview.com\/b" "https://static.tradingview.com/c" f.concat(
		["mobile_trading","real_brokers","broker_button"]
	);`), "http://x.in:1"))
	want := `"http://x.in:1/a" "http:\/\/x.in:1\/b" "https://static.tradingview.com/c" f.concat([]
	);`
	if got != want {
		t.Errorf("got %s", got)
	}
}

func TestAccountPagesAreBlocked(t *testing.T) {
	cfg := Config{BlockedPrefixes: tradingViewBlockedPrefixes}
	for path, want := range map[string]bool{
		"/accounts/logout/": true, "/settings/": true, "/pricing": true, "/ext-host/portfolio.tradingview.com/plaid/v1/x": true,
		"/chart/": false, "/accountsx": false, "/ext-host/portfolio.tradingview.com/portfolio/v1": false,
	} {
		if isBlockedPath(path, cfg) != want {
			t.Errorf("%s: want blocked=%v", path, want)
		}
	}
}

func TestLiveStreamOnly(t *testing.T) {
	r := httptest.NewRequest("GET", "/x", nil)
	if isLiveStream(r) {
		t.Error("a plain request must still prove its device")
	}
	r.Header.Set("Upgrade", "websocket")
	if !isLiveStream(r) || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		t.Error("websocket not recognised")
	}
}

func TestMainSiteIsNotReachableAsExtHost(t *testing.T) {
	for _, p := range []string{"/ext-host/www.tradingview.com/accounts/logout/", "/ext-host/in.tradingview.com/accounts/logout/", "/ext-host/tradingview.com/accounts/logout/", "/ext-host/WWW.tradingview.com/settings/"} {
		if _, _, ok := tradingViewUpstream(p); ok {
			t.Errorf("%s must be refused", p)
		}
	}
	if _, _, ok := tradingViewUpstream("/ext-host/pine-facade.tradingview.com/x"); !ok {
		t.Error("API hosts must stay reachable")
	}
}

func TestHTMLHidesSmsEmail(t *testing.T) {
	got := string(prepareTradingViewHTML([]byte(`var user = {"sms_email":"a@b.c","id":1}`), "https://trdv.upays.in"))
	if strings.Contains(got, "a@b.c") {
		t.Errorf("sms_email left in page: %s", got)
	}
}

func TestOffersAreEmptied(t *testing.T) {
	for path, want := range map[string]bool{"/api/v1/offers/": true, "/api/v1/offers": true, "/api/v1/symbols_list/": false, "/chart/": false} {
		if isTradingViewOffers(path) != want {
			t.Errorf("%s: want %v", path, want)
		}
	}
}
