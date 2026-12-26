package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestBypassAuthOpensLocalPanelHostWithoutSession(t *testing.T) {
	cfg := Config{BypassAuth: true, PanelDB: "local-mysql"}
	req := httptest.NewRequest(http.MethodGet, "http://eht.localhost:6611/dashboard-v2", nil)
	user, err := getAuthenticatedUser(req, cfg)
	if err != nil {
		t.Fatalf("local bypass still requires a session: %v", err)
	}
	if user != "local_dev" {
		t.Fatalf("user = %q", user)
	}
}

func TestPanelHostStillRequiresSessionWhenBypassIsOff(t *testing.T) {
	cfg := Config{PanelDB: "local-mysql"}
	req := httptest.NewRequest(http.MethodGet, "http://eht.localhost:6611/dashboard-v2", nil)
	if _, err := getAuthenticatedUser(req, cfg); err == nil {
		t.Fatal("panel host opened without a session")
	}
}
