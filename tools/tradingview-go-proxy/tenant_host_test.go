package main

import (
	"net/http/httptest"
	"testing"
)

func TestLogoutStaysOnResellerDomain(t *testing.T) {
	cfg := Config{PublicHost: "trdv.upays.in", PublicScheme: "https"}
	for _, host := range []string{"trdv.upays.in", "trdv.prideseotools.com"} {
		r := httptest.NewRequest("GET", "http://"+host+"/", nil)
		if got := tradingViewPublicBase(cfg, r, ""); got != "https://"+host {
			t.Errorf("%s: got %s", host, got)
		}
	}
}
