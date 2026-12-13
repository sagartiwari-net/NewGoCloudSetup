package main

import (
	"testing"
)

func TestNormalizeRequestHost(t *testing.T) {
	if got := normalizeRequestHost("SMRSPRO.PrideSeoTools.com:443"); got != "smrspro.prideseotools.com" {
		t.Fatalf("got %q", got)
	}
}

func TestLocalHostOnlyUsesDefaultWid(t *testing.T) {
	h := newPoolHub(115)
	if !h.isLocalHost("") || !h.isLocalHost("localhost") || !h.isLocalHost("127.0.0.1") {
		t.Fatal("expected localhost detection")
	}
	if h.isLocalHost("smrspro.prideseotools.com") {
		t.Fatal("public host must not be treated as local")
	}
	if h.isLocalHost("smrspro.upays.in") {
		t.Fatal("owner host must not be treated as local")
	}
}

func TestPublicHostNeverFallsBackToDefaultWid(t *testing.T) {
	h := newPoolHub(115)
	// Without panel, resolve must fail for public hosts — never silently return 115.
	panelAPIURL = "http://127.0.0.1:1" // closed port
	wid, err := h.resolveWebsiteID("smrspro.prideseotools.com")
	if err == nil || wid == 115 || wid > 0 {
		t.Fatalf("expected isolation failure, got wid=%d err=%v", wid, err)
	}
}
