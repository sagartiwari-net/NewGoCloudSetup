package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEHuntBrowserAuthCookiesExposeTokenTheSPAReads(t *testing.T) {
	header := "ZFSESSID=sess; token=jwt-token; local_username=owner@example.com; plan=elite; sbox-guid=guid; _csrf=csrf; SERVERID=srv"
	got := ehuntBrowserAuthCookies(header, false)
	if len(got) != 4 {
		t.Fatalf("cookies = %#v, want token, local_username, plan, ZFSESSID", got)
	}
	byName := map[string]*http.Cookie{}
	for _, c := range got {
		byName[c.Name] = c
		if c.Name != "ZFSESSID" && c.HttpOnly {
			t.Fatalf("%s must be readable by the EHunt SPA", c.Name)
		}
		if c.Secure {
			t.Fatalf("%s must not be Secure on local http", c.Name)
		}
		if c.Path != "/" {
			t.Fatalf("%s path = %q", c.Name, c.Path)
		}
	}
	if byName["token"] == nil || byName["token"].Value != "jwt-token" {
		t.Fatalf("token cookie = %#v", byName["token"])
	}
	if byName["local_username"] == nil || byName["local_username"].Value != "owner@example.com" {
		t.Fatalf("local_username cookie = %#v", byName["local_username"])
	}
	if byName["plan"] == nil || byName["plan"].Value != "elite" {
		t.Fatalf("plan cookie = %#v", byName["plan"])
	}
	if byName["ZFSESSID"] == nil || byName["ZFSESSID"].Value != "sess" || !byName["ZFSESSID"].HttpOnly {
		t.Fatalf("ZFSESSID cookie = %#v, extension login reads this cookie", byName["ZFSESSID"])
	}
	if byName["sbox-guid"] != nil || byName["_csrf"] != nil || byName["SERVERID"] != nil {
		t.Fatalf("unused server cookies leaked to the browser: %#v", got)
	}
}

func TestEHuntBrowserAuthCookiesSkipMissingToken(t *testing.T) {
	if got := ehuntBrowserAuthCookies("ZFSESSID=sess; plan=elite", true); len(got) != 0 {
		t.Fatalf("cookies = %#v, want none without a token", got)
	}
}

func TestApplyEHuntAuthorizationUsesAccountTokenWhenBrowserSendsNone(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "https://ehunt.ai/api/v1/user-subscription", nil)
	req.Header.Set("Authorization", "")
	applyEHuntAuthorization(req, "token=jwt-token; ZFSESSID=sess")
	if got := req.Header.Get("Authorization"); got != "jwt-token" {
		t.Fatalf("Authorization = %q", got)
	}

	req.Header.Set("Authorization", "browser-token")
	applyEHuntAuthorization(req, "token=jwt-token")
	if got := req.Header.Get("Authorization"); got != "browser-token" {
		t.Fatalf("existing Authorization was replaced: %q", got)
	}
}

func TestPatchEHuntCookieHostKeepsPortInURLs(t *testing.T) {
	in := []byte(`wu=()=>{const e=window.location.hostname.toLowerCase();return e==="eht.localhost:6611"||e.endsWith(".eht.localhost:6611")?".eht.localhost:6611":""};` +
		`const api="http://eht.localhost:6611/api/auth/get-token";`)
	out := string(patchEHuntCookieHost(in, "eht.localhost:6611"))
	if strings.Contains(out, `e==="eht.localhost:6611"`) || strings.Contains(out, `".eht.localhost:6611"`) {
		t.Fatalf("hostname checks still include the port:\n%s", out)
	}
	if !strings.Contains(out, `e==="eht.localhost"`) || !strings.Contains(out, `".eht.localhost"`) {
		t.Fatalf("hostname checks were not rewritten:\n%s", out)
	}
	if !strings.Contains(out, "http://eht.localhost:6611/api/auth/get-token") {
		t.Fatalf("API URL lost its port:\n%s", out)
	}
}

func TestMislabeledEHuntJSONIsNotTreatedAsHTML(t *testing.T) {
	body := []byte(`{"code":100000,"message":"success","data":"plugin-token"}`)
	if !ehuntBodyIsJSON("text/html; charset=utf-8", body) {
		t.Fatal("chrome-plug JSON labeled as text/html must stay JSON")
	}
	if ehuntBodyIsJSON("text/html; charset=utf-8", []byte("<!DOCTYPE html><html></html>")) {
		t.Fatal("real HTML must stay HTML")
	}
}

func TestEHuntForcedOfflineResponseIsDetected(t *testing.T) {
	body := []byte(`{"code":10001,"err_code":5,"msg":"Single device login, forced offline"}`)
	if !ehuntBodyForcedOffline(body) {
		t.Fatal("forced-offline login response was not detected")
	}
	if ehuntBodyForcedOffline([]byte(`{"code":100000,"msg":"success"}`)) {
		t.Fatal("successful login response was treated as forced offline")
	}
}

func TestEHuntLoginRedirectStopsWhenUpstreamSessionIsForcedOffline(t *testing.T) {
	cookie := "token=jwt; ZFSESSID=sess"
	if got := ehuntLoginRedirectUnlessOffline("/user/login", cookie, "/dashboard-v2", true); got != "" {
		t.Fatalf("forced-offline session bounced login to %q", got)
	}
	if got := ehuntLoginRedirectUnlessOffline("/user/login", cookie, "/dashboard-v2", false); got != "/dashboard-v2" {
		t.Fatalf("live session should still open the dashboard, got %q", got)
	}
}

func TestPatchEHuntForcedOfflineRedirectKeepsTheCurrentPage(t *testing.T) {
	in := []byte(`Gm=e=>{const t=pD(e),r=mD(e);if(!t&&!r)return!1;if(Bm)return!0;Bm=!0;const{clearToken:o}=Cn();o();const n=Fi(),a=n(t?{path:"/user/login",query:{dis:"1"}}:"/user/login");return window.location.replace(a),!0}`)
	out := string(patchEHuntForcedOfflineRedirect(in))
	if strings.Contains(out, "window.location.replace(a)") {
		t.Fatalf("forced-offline helper still reloads the page:\n%s", out)
	}
	if strings.Contains(out, "clearToken") {
		t.Fatalf("forced-offline helper still clears the browser token:\n%s", out)
	}
	plain := []byte(`location.replace("/dashboard-v2")`)
	if got := string(patchEHuntForcedOfflineRedirect(plain)); got != string(plain) {
		t.Fatalf("unrelated navigation was rewritten: %s", got)
	}
}

func TestEHuntForcedOfflineScriptKeepsDashboardFromBouncingToLogin(t *testing.T) {
	script := ehuntForcedOfflineStayScript()
	for _, want := range []string{"/user/login", `wrap(location, "replace")`, `wrap(location, "assign")`, `hookHref(location)`} {
		if !strings.Contains(script, want) {
			t.Fatalf("stay script missing %q", want)
		}
	}
}

func TestEHuntLoginPageRedirectsWhenAccountSessionExists(t *testing.T) {
	if got := ehuntLoginRedirect("/user/login", "token=jwt; ZFSESSID=sess", "/dashboard-v2"); got != "/dashboard-v2" {
		t.Fatalf("redirect = %q", got)
	}
	if got := ehuntLoginRedirect("/etsy-product-research", "token=jwt; ZFSESSID=sess", "/dashboard-v2"); got != "" {
		t.Fatalf("other pages should stay put, got %q", got)
	}
	if got := ehuntLoginRedirect("/user/login", "ZFSESSID=sess", "/dashboard-v2"); got != "" {
		t.Fatalf("missing token should keep the login page, got %q", got)
	}
}

func TestEHuntRewriteKeepsAmzPremiumHost(t *testing.T) {
	cfg := Config{
		TargetURL:  "https://ehunt.ai",
		CDNURL:     "https://api.ehunt.ai",
		PublicHost: "eht.upays.in",
	}
	pairs := buildDomainReplacements("https", "eht.amzpremiumsoftware.com", cfg)
	body := []byte(`https://ehunt.ai/dashboard-v2 https://api.ehunt.ai/api "ehunt.ai" https://eht.upays.in/dashboard-v2`)
	out := string(rewriteBody(body, pairs))
	if strings.Contains(out, "ehunt.ai") || strings.Contains(out, "eht.upays.in") {
		t.Fatalf("AmzPremium page still points at upstream or the owner host:\n%s", out)
	}
	if !strings.Contains(out, "https://eht.amzpremiumsoftware.com/dashboard-v2") {
		t.Fatalf("dashboard URL was not rewritten onto the AmzPremium host:\n%s", out)
	}
}

func TestEHuntRewriteKeepsTanveerHost(t *testing.T) {
	cfg := Config{
		TargetURL:  "https://ehunt.ai",
		CDNURL:     "https://api.ehunt.ai",
		PublicHost: "eht.upays.in",
	}
	pairs := buildDomainReplacements("https", "eht.prideseotools.com", cfg)
	body := []byte(`https://ehunt.ai/dashboard-v2 https://api.ehunt.ai/api "ehunt.ai" https://eht.upays.in/dashboard-v2`)
	out := string(rewriteBody(body, pairs))
	if strings.Contains(out, "ehunt.ai") || strings.Contains(out, "eht.upays.in") {
		t.Fatalf("Tanveer page still points at upstream or the owner host:\n%s", out)
	}
	if !strings.Contains(out, "https://eht.prideseotools.com/dashboard-v2") {
		t.Fatalf("dashboard URL was not rewritten onto the Tanveer host:\n%s", out)
	}
}

func TestEHuntIPRewriteDoesNotCreateInvalidDevHosts(t *testing.T) {
	cfg := Config{
		TargetURL:  "https://ehunt.ai",
		CDNURL:     "https://api.ehunt.ai",
		PublicHost: "127.0.0.1:6611",
	}
	pairs := buildDomainReplacements("http", "127.0.0.1:6611", cfg)
	body := []byte(`https://dev.ehunt.ai/login https://devapi.ehunt.ai/api https://ai.ehunt.ai/x https://dev.ai.ehunt.ai/x "dev.ehunt.ai" "devapi.ehunt.ai"`)
	out := string(rewriteBody(body, pairs))
	for _, bad := range []string{"dev.127.0.0.1", "devapi.127.0.0.1", "ai.127.0.0.1"} {
		if strings.Contains(out, bad) {
			t.Fatalf("rewrite created invalid host %s:\n%s", bad, out)
		}
	}
	if !strings.Contains(out, "http://127.0.0.1:6611/login") {
		t.Fatalf("dev site URL should stay on the proxy:\n%s", out)
	}
}

func TestLocalExtensionHostKeepsTheOpenedHost(t *testing.T) {
	cfg := Config{PublicHost: "eht.localhost:6611", PublicScheme: "http"}
	req, err := http.NewRequest(http.MethodGet, "http://127.0.0.1:6611/user/login", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "127.0.0.1:6611"
	if got := ehuntRequestPublicHost(req, cfg); got != "127.0.0.1:6611" {
		t.Fatalf("got %q, want the host the extension opened", got)
	}
	req.Host = "eht.localhost:6611"
	if got := ehuntRequestPublicHost(req, cfg); got != "eht.localhost:6611" {
		t.Fatalf("got %q", got)
	}
}

func TestPatchEHuntLocalUsernameCookieAllowsHTTP(t *testing.T) {
	in := []byte(`t=xo("local_username",{sameSite:"strict",secure:!0,path:"/"})`)
	out := string(patchEHuntLocalUsernameCookie(in, "http"))
	if !strings.Contains(out, `secure:!1`) {
		t.Fatalf("http proxy still forces a Secure local_username cookie:\n%s", out)
	}
	kept := string(patchEHuntLocalUsernameCookie(in, "https"))
	if !strings.Contains(kept, `secure:!0`) {
		t.Fatalf("https proxy should keep Secure local_username:\n%s", kept)
	}
}
