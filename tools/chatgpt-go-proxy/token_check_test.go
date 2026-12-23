package main

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestAccessTokenRevoked(t *testing.T) {
	calls, status, reply := 0, 401, `{"error":{"code":"token_revoked"}}`
	old := tokenHTTPClient
	defer func() { tokenHTTPClient = old }()
	tokenHTTPClient = func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(reply))}, nil
	}
	check := func(token string) bool {
		return accessTokenRevoked(context.Background(), []byte(`{"user":{},"accessToken":"`+token+`"}`), "c=1", "ua")
	}
	if !check("dead") || !check("dead") || calls != 1 {
		t.Fatalf("a revoked token must be found and remembered, calls=%d", calls)
	}
	if !logoutReasonNeedsLogin("logged_out_token_revoked") {
		t.Fatal("a revoked token must start the login job")
	}
	status, reply = 200, `{}`
	if check("new") || check("new") || calls != 2 {
		t.Fatalf("a new token must be live and remembered, calls=%d", calls)
	}
	status, reply = 403, `<html>Just a moment</html>`
	if check("blocked") {
		t.Fatal("a Cloudflare page is not a revoke")
	}
	status, reply = 401, `{"detail":"Unauthorized"}`
	if check("vague") {
		t.Fatal("an unclear 401 is not a revoke")
	}
	if accessTokenRevoked(context.Background(), []byte(`{"user":{}}`), "", "") {
		t.Fatal("no token means nothing to check")
	}
}
