package main

import (
	"net/http"
	"strings"
	"testing"
)

func TestOverlayStaysWithItsAccount(t *testing.T) {
	prepareWordtuneAccountCookie(1, "__session=eyJowner")
	prepareWordtuneAccountCookie(2, "__session=eyJreseller")
	h := http.Header{}
	h.Add("Set-Cookie", "__wtDeviceId=owner-device; Path=/")
	h.Add("Set-Cookie", "GAESA=owner-gaesa; Path=/")
	absorbUpstreamSetCookies(1, h, http.StatusOK)

	if got := prepareWordtuneAccountCookie(2, "__session=eyJreseller"); strings.Contains(got, "owner") {
		t.Fatalf("another account's cookies were sent: %s", got)
	}
	if got := prepareWordtuneAccountCookie(1, "__session=eyJowner"); !strings.Contains(got, "owner-device") {
		t.Fatalf("account lost its own cookies: %s", got)
	}
	if got := prepareWordtuneAccountCookie(1, "__session=eyJnew"); strings.Contains(got, "owner-device") {
		t.Fatalf("a new login kept the old cookies: %s", got)
	}
}
