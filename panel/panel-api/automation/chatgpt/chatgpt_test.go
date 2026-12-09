package chatgpt

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"panel-api/automation"
	"strings"
	"testing"
)

func TestMergeSessionFamilyDropsStaleTokenShape(t *testing.T) {
	stored := []automation.Cookie{
		{Name: "__Secure-next-auth.session-token", Value: "old-whole", Domain: "chatgpt.com", Path: "/"},
		{Name: "cf_clearance", Value: "keep-me", Domain: ".chatgpt.com", Path: "/"},
	}
	live := []automation.Cookie{
		{Name: "__Secure-next-auth.session-token.0", Value: "part0", Domain: "chatgpt.com", Path: "/"},
		{Name: "__Secure-next-auth.session-token.1", Value: "part1", Domain: "chatgpt.com", Path: "/"},
	}
	merged := mergeSessionFamily(stored, live)
	if hasName(merged, "__Secure-next-auth.session-token") {
		t.Fatal("unchunked stale session-token must be dropped after chunked rotate")
	}
	if !hasName(merged, "__Secure-next-auth.session-token.0") || !hasName(merged, "__Secure-next-auth.session-token.1") {
		t.Fatal("rotated chunked session tokens missing")
	}
	if !hasName(merged, "cf_clearance") {
		t.Fatal("non-session cookie must stay")
	}
}

func TestRefreshRotatesSessionTokens(t *testing.T) {
	const savedAgent = "Mozilla/5.0 Chrome/131 ChatGPTTest"
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != savedAgent {
			http.Error(w, "wrong agent", http.StatusForbidden)
			return
		}
		cookie := r.Header.Get("Cookie")
		if !strings.Contains(cookie, "__Secure-next-auth.session-token") {
			http.Error(w, "missing session", http.StatusUnauthorized)
			return
		}
		calls++
		if r.URL.Path == "/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		if !strings.HasPrefix(r.URL.Path, "/api/auth/session") {
			http.NotFound(w, r)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: "__Secure-next-auth.session-token.0", Value: "fresh-0", Path: "/", Secure: true, HttpOnly: true})
		http.SetCookie(w, &http.Cookie{Name: "__Secure-next-auth.session-token.1", Value: "fresh-1", Path: "/", Secure: true, HttpOnly: true})
		_ = json.NewEncoder(w).Encode(map[string]any{
			"accessToken": "tok",
			"user":        map[string]string{"id": "u1", "email": "a@b.c"},
		})
	}))
	defer srv.Close()
	sessionURL = srv.URL + "/api/auth/session"
	sessionRefreshURL = srv.URL + "/api/auth/session?refresh=true"
	homeURL = srv.URL + "/"
	t.Cleanup(func() {
		sessionURL = "https://chatgpt.com/api/auth/session"
		sessionRefreshURL = "https://chatgpt.com/api/auth/session?refresh=true"
		homeURL = "https://chatgpt.com/"
	})

	ctx := automation.WithUserAgent(context.Background(), savedAgent)
	ok, updated, err := Recipe{}.Check(ctx, []automation.Cookie{
		{Name: "__Secure-next-auth.session-token", Value: "saved", Domain: "chatgpt.com", HostOnly: true, Path: "/", Secure: true},
		{Name: "cf_clearance", Value: "cf", Domain: ".chatgpt.com", Path: "/"},
	})
	if err != nil || !ok {
		t.Fatalf("check ok=%v err=%v calls=%d", ok, err, calls)
	}
	if hasName(updated, "__Secure-next-auth.session-token") {
		t.Fatal("stale unchunked token still present")
	}
	if !hasName(updated, "__Secure-next-auth.session-token.0") || !hasName(updated, "__Secure-next-auth.session-token.1") {
		t.Fatalf("rotated tokens missing: %s", automation.Names(updated))
	}
	tool, err := Recipe{}.Capture(ctx, updated, "https://cht.amzpremiumsoftware.com")
	if err != nil || !hasSessionToken(tool) {
		t.Fatalf("capture err=%v names=%s", err, automation.Names(tool))
	}
}

func TestDeadSessionIsRejected(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/" {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{}`))
	}))
	defer srv.Close()
	sessionURL = srv.URL + "/api/auth/session"
	sessionRefreshURL = srv.URL + "/api/auth/session?refresh=true"
	homeURL = srv.URL + "/"
	t.Cleanup(func() {
		sessionURL = "https://chatgpt.com/api/auth/session"
		sessionRefreshURL = "https://chatgpt.com/api/auth/session?refresh=true"
		homeURL = "https://chatgpt.com/"
	})
	ok, _, err := Recipe{}.Check(context.Background(), []automation.Cookie{
		{Name: "__Secure-next-auth.session-token.0", Value: "dead", Domain: "chatgpt.com", Path: "/"},
	})
	if ok || err == nil || err.Error() != automation.ErrCookieRejected.Error() {
		t.Fatalf("want cookie rejected, ok=%v err=%v", ok, err)
	}
}

func TestLoginNeedsStoredCookie(t *testing.T) {
	_, err := Recipe{}.Login(context.Background(), "user", "")
	if err == nil || err.Error() != automation.ErrStoredCookie.Error() {
		t.Fatalf("want stored cookie err, got %v", err)
	}
}

func hasName(cookies []automation.Cookie, name string) bool {
	for _, cookie := range cookies {
		if cookie.Name == name && cookie.Value != "" {
			return true
		}
	}
	return false
}
