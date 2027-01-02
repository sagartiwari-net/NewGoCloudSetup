package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestRotatedLoginStaysWithItsAccount(t *testing.T) {
	owner := ToolAccount{ID: 1, Cookie: "closerscopy_session_ccv2=owner-saved; XSRF-TOKEN=owner-x"}
	reseller := ToolAccount{ID: 2, Cookie: "closerscopy_session_ccv2=reseller-saved; XSRF-TOKEN=reseller-x"}

	h := http.Header{}
	h.Add("Set-Cookie", "closerscopy_session_ccv2=owner-rotated; Path=/")
	h.Add("Set-Cookie", "XSRF-TOKEN=owner-x2; Path=/")
	absorbUpstreamSetCookies(owner, h)
	storeCsrfPlainFromHTML(owner, []byte(`<meta name="csrf-token" content="owner-plain">`))

	if got := applyDynamicCookies(owner, owner.Cookie); !strings.Contains(got, "owner-rotated") || !strings.Contains(got, "owner-x2") {
		t.Fatalf("owner lost its rotated login: %s", got)
	}
	if got := applyDynamicCookies(reseller, reseller.Cookie); got != reseller.Cookie {
		t.Fatalf("reseller got another account's login: %s", got)
	}
	body := []byte("_token=mine&a=1")
	if got := string(syncPostCsrfToken(reseller, body, "application/x-www-form-urlencoded")); got != string(body) {
		t.Fatalf("reseller form token changed: %s", got)
	}
	if got := string(syncPostCsrfToken(owner, body, "application/x-www-form-urlencoded")); !strings.Contains(got, "owner-plain") {
		t.Fatalf("owner form token not refreshed: %s", got)
	}

	req, _ := http.NewRequest(http.MethodPost, "https://www.closerscopy.com/x", nil)
	in, _ := http.NewRequest(http.MethodPost, "https://clsr.prideseotools.com/x", nil)
	injectUpstreamCsrf(reseller, req, in, Config{PanelDB: "x"})
	if req.Header.Get("X-XSRF-TOKEN") != "" || req.Header.Get("X-CSRF-TOKEN") != "" {
		t.Fatalf("reseller request got another account's CSRF: %v", req.Header)
	}

	owner.Cookie = "closerscopy_session_ccv2=owner-new"
	if got := applyDynamicCookies(owner, owner.Cookie); got != owner.Cookie {
		t.Fatalf("a newly saved cookie was overridden: %s", got)
	}
}
