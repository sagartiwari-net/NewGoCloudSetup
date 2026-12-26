package main

import (
	"net/http"
	"testing"
)

func TestCdnCacheKeyIncludesHost(t *testing.T) {
	upays, _ := http.NewRequest(http.MethodGet, "https://hhlm.upays.in/cdn-proxy/app.js", nil)
	upays.Host = "hhlm.upays.in"
	seogb, _ := http.NewRequest(http.MethodGet, "https://hhlm.seogbtools.com/cdn-proxy/app.js", nil)
	seogb.Host = "hhlm.seogbtools.com"
	if cdnCacheKey(upays) == "" || cdnCacheKey(upays) == cdnCacheKey(seogb) {
		t.Fatalf("host-specific cache keys required: %q vs %q", cdnCacheKey(upays), cdnCacheKey(seogb))
	}
}

func TestCdnCacheKeySeparatesTanveerEHuntHost(t *testing.T) {
	owner, _ := http.NewRequest(http.MethodGet, "https://eht.upays.in/cdn-proxy/app.js", nil)
	owner.Host = "eht.upays.in"
	tanveer, _ := http.NewRequest(http.MethodGet, "https://eht.prideseotools.com/cdn-proxy/app.js", nil)
	tanveer.Host = "eht.prideseotools.com"
	if cdnCacheKey(owner) == "" || cdnCacheKey(owner) == cdnCacheKey(tanveer) {
		t.Fatalf("Tanveer EHunt cache must stay separate: %q vs %q", cdnCacheKey(owner), cdnCacheKey(tanveer))
	}
}
