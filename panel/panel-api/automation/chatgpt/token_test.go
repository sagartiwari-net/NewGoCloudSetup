package chatgpt

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"panel-api/automation"
)

func TestRevokedTokenIsNotALiveSession(t *testing.T) {
	status, reply := 200, `{}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/backend-api/me" {
			if r.Header.Get("Authorization") != "Bearer eyTest" {
				t.Errorf("wrong token sent")
			}
			w.WriteHeader(status)
			fmt.Fprint(w, reply)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"user":{"email":"a@example.com"},"accessToken":"eyTest"}`)
	}))
	defer srv.Close()
	a, b, c := sessionURL, sessionRefreshURL, homeURL
	defer func() { sessionURL, sessionRefreshURL, homeURL = a, b, c }()
	sessionURL, sessionRefreshURL, homeURL = srv.URL+"/s", srv.URL+"/r", srv.URL+"/"
	cookies := []automation.Cookie{{Name: "__Secure-next-auth.session-token", Value: "x"}}

	for _, tc := range []struct {
		status int
		reply  string
		live   bool
	}{
		{200, `{}`, true},
		{401, `{"error":{"code":"token_revoked"},"status":401}`, false},
		{401, `{"error":{"code":"token_invalidated"}}`, false},
		{401, `{"detail":"Unauthorized"}`, true},
		{403, `<html>Just a moment</html>`, true},
		{500, `{"error":{"code":"token_revoked"}}`, true},
	} {
		status, reply = tc.status, tc.reply
		ok, reason := ProbeSession(context.Background(), cookies)
		if ok != tc.live || (!ok && reason != reasonTokenRevoked) {
			t.Errorf("%d %s: ok=%v reason=%s", tc.status, tc.reply, ok, reason)
		}
		valid, _, err := Recipe{}.Check(context.Background(), cookies)
		if valid != tc.live || err != nil {
			t.Errorf("%d %s: check=%v err=%v", tc.status, tc.reply, valid, err)
		}
	}
}
