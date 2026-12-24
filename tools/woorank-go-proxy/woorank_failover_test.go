package main

import (
	"strings"
	"testing"
)

func TestLoggedOutOnlyOnRefusedLogin(t *testing.T) {
	const translations = `"translations":{"labels":{"error_403":"You are not authorized to access this page"}}`
	loggedIn := []byte(`<script>window.__INITIAL_STATE__ = {"user":{"id":1},` + translations + `}</script>`)
	noLogin := []byte(`<script>window.__INITIAL_STATE__ = {"user":{},` + translations + `,"error":{"message":"session auth error"},"statusCode":403}</script>`)
	for name, c := range map[string]struct {
		status int
		body   []byte
		want   bool
	}{
		"working login":       {200, loggedIn, false},
		"one forbidden page":  {403, loggedIn, false},
		"refused login":       {403, noLogin, true},
		"unauthorized":        {401, nil, true},
		"cloudflare refusal":  {403, []byte("<title>Just a moment...</title>"), false},
		"temporary 5xx error": {502, noLogin, false},
	} {
		if got := woorankLoggedOutHTML(c.status, c.body); got != c.want {
			t.Errorf("%s: got %v", name, got)
		}
	}
	if strings.Contains(woorankLoginWallWatchScript(), "textContent) ||") || strings.Contains(woorankLoginWallWatchScript(), "document.body.textContent") {
		t.Error("the page check must read visible text only")
	}
}
