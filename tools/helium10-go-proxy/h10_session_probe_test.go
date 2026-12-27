package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAccountLoggedOutOnlyOnClearAnswer(t *testing.T) {
	real := httpClient // it always speaks TLS, the test server does not
	httpClient = http.DefaultClient
	defer func() { httpClient = real }()
	for i, tc := range []struct {
		status int
		body   string
		want   bool
	}{
		{200, `{"logged":false,"plan":"Helium10_Free"}`, true},
		{200, `{"logged":true}`, false},
		{200, `{}`, false},
		{200, `<html>blocked</html>`, false},
		{401, `{"logged":false}`, false},
		{503, ``, false},
	} {
		calls := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			calls++
			if r.URL.Path != "/extension/check-login" || r.Header.Get("Cookie") != "sid=x" {
				t.Errorf("unexpected request %s cookie=%q", r.URL.Path, r.Header.Get("Cookie"))
			}
			w.WriteHeader(tc.status)
			w.Write([]byte(tc.body))
		}))
		cfg := Config{TargetURL: srv.URL, UserAgent: "test"}
		acc := ToolAccount{ID: 1000 + i, Cookie: "sid=x"}
		if got := h10AccountLoggedOut(context.Background(), cfg, acc); got != tc.want {
			t.Errorf("%d %s: got %v", tc.status, tc.body, got)
		}
		if tc.want && calls != 2 {
			t.Errorf("asked %d times before giving up, want 2", calls)
		}
		if tc.body == `{"logged":true}` {
			h10AccountLoggedOut(context.Background(), cfg, acc)
			if calls != 1 {
				t.Errorf("live account asked %d times, want 1", calls)
			}
		}
		srv.Close()
	}
	if h10AccountLoggedOut(context.Background(), Config{TargetURL: "http://127.0.0.1:1"}, ToolAccount{ID: 2000, Cookie: "sid=x"}) {
		t.Error("a network error must not sign the account out")
	}
}

func TestIsPageLoad(t *testing.T) {
	for _, tc := range []struct {
		path, dest, accept string
		want               bool
	}{
		{"/black-box/products", "document", "text/html", true},
		{"/black-box/products", "", "text/html,*/*", true},
		{"/black-box/products", "empty", "*/*", false},
		{"/api/v1/site/token", "", "text/html", false},
		{"/extra-cdn-1/container/a.js", "script", "*/*", false},
	} {
		r := httptest.NewRequest(http.MethodGet, tc.path, nil)
		r.Header.Set("Sec-Fetch-Dest", tc.dest)
		r.Header.Set("Accept", tc.accept)
		if got := h10IsPageLoad(r, tc.path); got != tc.want {
			t.Errorf("%+v: got %v", tc, got)
		}
	}
}

func TestUnavailablePageHidesInternals(t *testing.T) {
	w := httptest.NewRecorder()
	r := httptest.NewRequest(http.MethodGet, "/black-box/products", nil)
	acc := ToolAccount{ID: 1, Name: "Secret Account Name", Cookie: "sid=x"}
	serveH10AccountSwitch(w, r, Config{}, "test-session", "user", acc, "h10_logged_out")
	page := strings.ToLower(w.Body.String())
	for _, word := range []string{"cookie", "proxy", "panel", "secret account name", "location.replace"} {
		if strings.Contains(page, word) {
			t.Errorf("customer page contains %q", word)
		}
	}
	if !strings.Contains(page, "unavailable right now") {
		t.Error("message missing")
	}
}
