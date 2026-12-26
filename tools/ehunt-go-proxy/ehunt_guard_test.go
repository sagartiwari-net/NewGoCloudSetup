package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestRewriteEHuntChromeStoreURLsPointsRankAndTagsAtOurInstallPages(t *testing.T) {
	in := []byte(`window.open("https://chromewebstore.google.com/detail/ehunt-etsy-rank-tool/pmpgnefoilpinnblccjddomajohmbpko?utm_source=dashboard-install-extension1");window.open("https://chrome.google.com/webstore/detail/etsy-tags-tool-for-etsy-h/gklpapkocdbjkkhnjbfoggglolmjcpfn?utm_source=dashboard-install-extension2");`)
	out := string(rewriteEHuntChromeStoreURLs(in, "http://eht.localhost:6611"))
	if strings.Contains(out, "chromewebstore.google.com") || strings.Contains(out, "chrome.google.com/webstore") {
		t.Fatalf("official store URL still present:\n%s", out)
	}
	if !strings.Contains(out, "http://eht.localhost:6611/ext-install-rank") {
		t.Fatalf("rank install link missing:\n%s", out)
	}
	if !strings.Contains(out, "http://eht.localhost:6611/ext-install-tags") {
		t.Fatalf("tags install link missing:\n%s", out)
	}
}

func TestRewriteEHuntChromeStoreURLsStayOnTanveerHost(t *testing.T) {
	in := []byte(`window.open("https://chromewebstore.google.com/detail/ehunt-etsy-rank-tool/pmpgnefoilpinnblccjddomajohmbpko")`)
	out := string(rewriteEHuntChromeStoreURLs(in, "https://eht.prideseotools.com"))
	if !strings.Contains(out, "https://eht.prideseotools.com/ext-install-rank") {
		t.Fatalf("Tanveer install link missing:\n%s", out)
	}
	if strings.Contains(out, "eht.upays.in") {
		t.Fatalf("Tanveer page was sent to the owner host:\n%s", out)
	}
}

func TestRewriteEHuntChromeStoreURLsRewritesEscapedJSONAndLeavesOtherStores(t *testing.T) {
	in := []byte(`{"rank":"https:\/\/chromewebstore.google.com\/detail\/ehunt-etsy-rank-tool\/pmpgnefoilpinnblccjddomajohmbpko","other":"https://chromewebstore.google.com/detail/etsy-sale/ghnjojhkdncaipbfchceeefgkkdpaelk"}`)
	out := string(rewriteEHuntChromeStoreURLs(in, "https://eht.upays.in"))
	if !strings.Contains(out, `https:\/\/eht.upays.in\/ext-install-rank`) {
		t.Fatalf("escaped rank URL was not rewritten:\n%s", out)
	}
	if !strings.Contains(out, "ghnjojhkdncaipbfchceeefgkkdpaelk") {
		t.Fatalf("unrelated store URL should stay:\n%s", out)
	}
}

func TestEHuntAccountControlBlockedCoversLogoutProfilePricingAndLocales(t *testing.T) {
	blocked := []string{
		"/user/logout",
		"/api/auth/logout",
		"/cn/user/logout",
	}
	for _, path := range blocked {
		if !ehuntAccountControlBlocked(path) {
			t.Fatalf("%s should be blocked", path)
		}
	}
	open := []string{
		"/dashboard-v2",
		"/favorite-analytics",
		"/cn/favorite-analytics",
		"/ext-install-rank",
		"/api/user/info",
		"/user/login",
		"/user/profile",
		"/pricing",
		"/cn/pricing",
		"/subscription-management",
		"/cn/subscription-management",
		"/my-team",
		"/workspace-api",
		"/shop-authorization",
		"/user/invoices",
		"/user/plans",
	}
	for _, path := range open {
		if ehuntAccountControlBlocked(path) {
			t.Fatalf("%s should stay open", path)
		}
	}
}

func TestStripEHuntDropShippingRemovesSellerCenterLink(t *testing.T) {
	in := []byte(`<a href="/dashboard-v2">Dashboard</a><a href="https://sellercenter.io/sales-tracking?utm_source=ehunt" target="_blank"><span>DropShipping</span></a>`)
	out := string(stripEHuntDropShipping(in))
	if strings.Contains(out, "sellercenter.io") || strings.Contains(out, "DropShipping") {
		t.Fatalf("DropShipping link still present:\n%s", out)
	}
	if !strings.Contains(out, `href="/dashboard-v2"`) {
		t.Fatalf("unrelated link was removed:\n%s", out)
	}
}

func TestEHuntGuardScriptDeletesAccountControlsAndShowsPanelUsername(t *testing.T) {
	script := ehuntGuardScript("reseller-ali", "/dashboard-v2")
	for _, want := range []string{
		"reseller-ali",
		"/dashboard-v2",
		"Profile",
		"Logout",
		"Etsy Shop",
		"My Team",
		"API Workspace",
		"pmpgnefoilpinnblccjddomajohmbpko",
		"gklpapkocdbjkkhnjbfoggglolmjcpfn",
		"/ext-install-rank",
		"/ext-install-tags",
		"/subscription-management",
		"/api/auth/logout",
		"sellercenter.io",
		"DropShipping",
		".remove()",
	} {
		if !strings.Contains(script, want) {
			t.Fatalf("guard script missing %q", want)
		}
	}
	if !strings.Contains(script, "var REMOVED =") {
		t.Fatal("profile links must still be deleted after those URLs are unblocked")
	}
	if strings.Contains(script, "display:none") || strings.Contains(script, "visibility:hidden") {
		t.Fatal("account controls must be removed from the DOM, not only hidden")
	}
	if strings.Contains(script, "figmatoo@") {
		t.Fatal("guard script must not embed the shared EHunt account email")
	}
}

func TestEHuntPickDisplayUsernamePrefersPanelSessionUser(t *testing.T) {
	if got := ehuntPickDisplayUsername("panel-user", "local_dev"); got != "panel-user" {
		t.Fatalf("got %q", got)
	}
	if got := ehuntPickDisplayUsername("", "member-9"); got != "member-9" {
		t.Fatalf("got %q", got)
	}
	if got := ehuntPickDisplayUsername("", "public_asset"); got != "" {
		t.Fatalf("public asset should not become a display name, got %q", got)
	}
}

func TestEHuntLogoutRedirectKeepsPanelSession(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "http://eht.localhost:6611/user/logout", nil)
	req.AddCookie(&http.Cookie{Name: "ct_session", Value: "keep-me"})
	rec := httptest.NewRecorder()
	ehuntRefuseLogout(rec, req, Config{HomePath: "/dashboard-v2"})
	if rec.Code != http.StatusFound {
		t.Fatalf("status = %d", rec.Code)
	}
	if loc := rec.Header().Get("Location"); loc != "/dashboard-v2" {
		t.Fatalf("location = %q", loc)
	}
	for _, c := range rec.Result().Cookies() {
		if c.Name == "ct_session" && (c.MaxAge < 0 || c.Value == "") {
			t.Fatal("logout redirect must not clear the panel session")
		}
	}
}
