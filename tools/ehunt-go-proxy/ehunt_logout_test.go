package main

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestEHuntResponseLoggedOutDetectsDeadSessionAndIgnoresSuccess(t *testing.T) {
	dead := [][]byte{
		[]byte(`{"code":10001,"err_code":5,"msg":"Single device login, forced offline"}`),
		[]byte(`{"code":10001,"msg":"No Valid Token"}`),
	}
	for _, body := range dead {
		if !ehuntResponseLoggedOut(body) {
			t.Fatalf("logged-out response was missed: %s", body)
		}
	}
	if !ehuntResponseLoggedOut([]byte(`{"code":100000,"data":{"is_login":false,"token":""}}`)) {
		t.Fatal("get-token with is_login false must count as logged out")
	}
	live := [][]byte{
		[]byte(`{"code":100000,"msg":"success"}`),
		[]byte(`{"code":100000,"data":{"is_login":true,"token":"jwt"}}`),
		[]byte(`{"code":200,"data":{}}`),
		[]byte(`not-json`),
	}
	for _, body := range live {
		if ehuntResponseLoggedOut(body) {
			t.Fatalf("live response was treated as logout: %s", body)
		}
	}
}

func TestEHuntLogoutWatchScriptSwitchesWhenTheAPISessionDies(t *testing.T) {
	script := ehuntLogoutWatchScript("/dashboard-v2")
	for _, want := range []string{"10001", "/__ehunt_switch", "/dashboard-v2", "fetch", "XMLHttpRequest"} {
		if !strings.Contains(script, want) {
			t.Fatalf("logout watch script missing %q", want)
		}
	}
}

func TestEHuntMappedCookieWithoutTokenIsLoggedOut(t *testing.T) {
	if !ehuntAccountCookieLoggedOut("ZFSESSID=sess; plan=null") {
		t.Fatal("a mapped cookie with no token must count as logged out")
	}
	if ehuntAccountCookieLoggedOut("token=jwt; ZFSESSID=sess") {
		t.Fatal("a mapped cookie with a token must not count as logged out by itself")
	}
}

func TestClearEHuntBrowserAuthCookiesExpiresHostAndDomainCopies(t *testing.T) {
	rec := httptest.NewRecorder()
	clearEHuntBrowserAuthCookies(rec, false, "eht.localhost:6611")
	got := strings.Join(rec.Result().Header.Values("Set-Cookie"), "\n")
	for _, name := range []string{"token=", "local_username=", "plan=", "ZFSESSID="} {
		if !strings.Contains(got, name) {
			t.Fatalf("missing expiry for %s in %s", name, got)
		}
	}
	if !strings.Contains(got, "Domain=eht.localhost") {
		t.Fatalf("domain-scoped auth cookies were not expired: %s", got)
	}
	if strings.Contains(got, "Domain=eht.localhost:6611") {
		t.Fatal("cookie domain must not include the port")
	}
}

func TestEHuntExpiredCookieNoticeNamesTheMappedAccount(t *testing.T) {
	heading, message, badge := ehuntLogoutExpiredNotice("owner-1")
	if heading != "EHunt cookie expired" {
		t.Fatalf("heading = %q", heading)
	}
	if !strings.Contains(message, "mapped account: owner-1") {
		t.Fatalf("message must name the mapped account, got %q", message)
	}
	if strings.Contains(message, "No other mapped account") {
		t.Fatalf("expired cookie notice must not say the account is unmapped: %q", message)
	}
	if badge == "Checking the next account" {
		t.Fatal("an expired mapped cookie must not look like a switch is still running")
	}
}

func TestEHuntExpiredCookieNoticeSaysWhenNothingIsMapped(t *testing.T) {
	heading, message, _ := ehuntLogoutExpiredNotice("")
	if heading != "No mapped account" {
		t.Fatalf("heading = %q", heading)
	}
	if !strings.Contains(strings.ToLower(message), "no ehunt account is mapped") {
		t.Fatalf("unmapped notice = %q", message)
	}
}

func TestEHuntLogoutSwitchOnlyRunsForADeadSession(t *testing.T) {
	if ehuntShouldSwitchLoggedOutAccount(false) {
		t.Fatal("a live EHunt session must stay on the current account")
	}
	if !ehuntShouldSwitchLoggedOutAccount(true) {
		t.Fatal("a logged-out EHunt session must try the next account")
	}
}
