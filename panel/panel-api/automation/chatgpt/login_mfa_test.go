package chatgpt

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"panel-api/automation"
	"testing"
	"time"
)

// fakeOpenAI mimics the sign-in steps: password -> (optional) 2FA -> callback -> session.
func fakeOpenAI(t *testing.T, mfa bool, secret string) (restore func(), verifyCalls *int) {
	t.Helper()
	calls := 0
	mux := http.NewServeMux()
	var base string
	js := func(w http.ResponseWriter, v any) { _ = json.NewEncoder(w).Encode(v) }
	mux.HandleFunc("/csrf", func(w http.ResponseWriter, r *http.Request) { js(w, map[string]string{"csrfToken": "c"}) })
	mux.HandleFunc("/signin", func(w http.ResponseWriter, r *http.Request) { js(w, map[string]string{"url": base + "/authorize"}) })
	mux.HandleFunc("/authorize", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/sentinel", func(w http.ResponseWriter, r *http.Request) { js(w, map[string]string{"token": "s"}) })
	mux.HandleFunc("/continue", func(w http.ResponseWriter, r *http.Request) { js(w, map[string]string{}) })
	mux.HandleFunc("/pwpage", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/password", func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		if b["password"] != "pw" {
			http.Error(w, "bad", http.StatusUnauthorized)
			return
		}
		if mfa {
			js(w, map[string]any{"continue_url": base + "/mfa-challenge/factor-1", "page": map[string]any{"type": "mfa_challenge"}})
			return
		}
		js(w, map[string]any{"continue_url": base + "/callback"})
	})
	mux.HandleFunc("/mfa/issue", func(w http.ResponseWriter, r *http.Request) { js(w, map[string]string{}) })
	mux.HandleFunc("/mfa/verify", func(w http.ResponseWriter, r *http.Request) {
		calls++
		var b map[string]string
		_ = json.NewDecoder(r.Body).Decode(&b)
		ok := false
		for _, d := range []time.Duration{0, -30 * time.Second, 30 * time.Second} {
			if c, _ := automation.TOTP(secret, time.Now().Add(d)); c == b["code"] {
				ok = true
			}
		}
		if b["id"] != "factor-1" || !ok {
			http.Error(w, "wrong code", http.StatusBadRequest)
			return
		}
		js(w, map[string]any{"continue_url": base + "/callback"})
	})
	mux.HandleFunc("/callback", func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "__Secure-next-auth.session-token", Value: "fresh", Path: "/"})
	})
	mux.HandleFunc("/session", func(w http.ResponseWriter, r *http.Request) {
		js(w, map[string]any{"accessToken": "tok", "user": map[string]string{"id": "u", "email": "a@b.c"}})
	})
	srv := httptest.NewServer(mux)
	base = srv.URL
	old := [...]string{sessionURL, homeURL, csrfURL, signinURL, sentinelURL, authContinueURL, authPasswordPage, authPasswordURL, authMFAIssueURL, authMFAVerifyURL}
	sessionURL, homeURL, csrfURL, signinURL = base+"/session", base+"/", base+"/csrf", base+"/signin"
	sentinelURL, authContinueURL, authPasswordPage, authPasswordURL = base+"/sentinel", base+"/continue", base+"/pwpage", base+"/password"
	authMFAIssueURL, authMFAVerifyURL = base+"/mfa/issue", base+"/mfa/verify"
	return func() {
		sessionURL, homeURL, csrfURL, signinURL, sentinelURL = old[0], old[1], old[2], old[3], old[4]
		authContinueURL, authPasswordPage, authPasswordURL, authMFAIssueURL, authMFAVerifyURL = old[5], old[6], old[7], old[8], old[9]
		srv.Close()
	}, &calls
}

const testSecret = "GEZDGNBVGY3TQOJQGEZDGNBVGY3TQOJQ"

func TestLoginAnswersTwoFactor(t *testing.T) {
	restore, calls := fakeOpenAI(t, true, testSecret)
	defer restore()
	ctx := WithLoginTOTP(context.Background(), "gezd gnbv-gy3t qojq gezdgnbvgy3tqojq")
	cookies, err := Recipe{}.Login(ctx, "a@b.c", "pw")
	if err != nil {
		t.Fatalf("login with 2FA failed: %v", err)
	}
	if !hasSessionToken(cookies) || *calls != 1 {
		t.Fatalf("expected session cookie and one verify call, got calls=%d", *calls)
	}
}

func TestLoginWithoutKeyReportsMFARequired(t *testing.T) {
	restore, calls := fakeOpenAI(t, true, testSecret)
	defer restore()
	_, err := Recipe{}.Login(context.Background(), "a@b.c", "pw")
	if !errors.Is(err, ErrMFARequired) || *calls != 0 {
		t.Fatalf("want ErrMFARequired and no verify call, got err=%v calls=%d", err, *calls)
	}
}

func TestLoginWrongKeyIsRejected(t *testing.T) {
	restore, _ := fakeOpenAI(t, true, testSecret)
	defer restore()
	ctx := WithLoginTOTP(context.Background(), "MFRGGZDFMZTWQ2LK")
	_, err := Recipe{}.Login(ctx, "a@b.c", "pw")
	if err == nil {
		t.Fatal("wrong key must fail")
	}
}

func TestLoginWithoutTwoFactorStillWorks(t *testing.T) {
	restore, calls := fakeOpenAI(t, false, testSecret)
	defer restore()
	ctx := WithLoginTOTP(context.Background(), testSecret) // key saved but account has no 2FA: must be ignored
	_, err := Recipe{}.Login(ctx, "a@b.c", "pw")
	if err != nil || *calls != 0 {
		t.Fatalf("plain login broke: err=%v calls=%d", err, *calls)
	}
}
