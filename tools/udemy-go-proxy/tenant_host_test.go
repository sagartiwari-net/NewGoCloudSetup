package main

import (
	"net/http/httptest"
	"testing"
)

func TestLogoutStaysOnResellerDomain(t *testing.T) {
	cfg := Config{PublicHost: "udmy.upays.in", PublicScheme: "https"}
	for _, host := range []string{"udmy.upays.in", "udmy.prideseotools.com"} {
		r := httptest.NewRequest("GET", "http://"+host+"/", nil)
		if got := udemyPublicBase(cfg, r, ""); got != "https://"+host {
			t.Errorf("%s: got %s", host, got)
		}
	}
}

func TestStaticCacheIsPerHost(t *testing.T) {
	putStaticCached("udmy.upays.in", "GET", "/x/app.css", 200, "text/css", "", []byte("a"))
	if getStaticCached("udmy.upays.in", "GET", "/x/app.css") == nil {
		t.Error("own copy missing")
	}
	if getStaticCached("udmy.prideseotools.com", "GET", "/x/app.css") != nil {
		t.Error("another domain got this copy")
	}
}
