package sellthetrend

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"panel-api/automation"
)

// site acts like Laravel: a live session or a remember cookie opens the dashboard and gets fresh cookies.
func site(t *testing.T, broken bool) {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/dashboard/desk" || r.Method != http.MethodGet {
			t.Errorf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if broken {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		session, _ := r.Cookie(sessionCookie)
		remember, _ := r.Cookie("remember_web_abc")
		if (session == nil || session.Value != "live") && (remember == nil || remember.Value != "good") {
			http.Redirect(w, r, origin+"/login", http.StatusFound)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: "renewed", Path: "/", MaxAge: 600, HttpOnly: true})
		http.SetCookie(w, &http.Cookie{Name: "XSRF-TOKEN", Value: "x2", Path: "/"})
	}))
	old := origin
	origin = server.URL
	t.Cleanup(func() { origin = old; server.Close() })
}

func value(cookies []automation.Cookie, name string) string {
	var found []string
	for _, cookie := range cookies {
		if cookie.Name == name {
			found = append(found, cookie.Value)
		}
	}
	return strings.Join(found, ",")
}

func TestCheckRenewsTheSession(t *testing.T) {
	site(t, false)
	remember := automation.Cookie{Name: "remember_web_abc", Value: "good", Domain: "www.sellthetrend.com"}
	for name, session := range map[string]string{"live session": "live", "ended session with remember me": "old"} {
		ok, got, err := Recipe{}.Check(context.Background(), []automation.Cookie{
			{Name: sessionCookie, Value: "stale-copy", Domain: ".sellthetrend.com"},
			{Name: sessionCookie, Value: session, Domain: "www.sellthetrend.com"}, remember,
		})
		if !ok || err != nil || value(got, sessionCookie) != "renewed" || value(got, "remember_web_abc") != "good" || value(got, "XSRF-TOKEN") != "x2" {
			t.Fatalf("%s: ok=%v err=%v names=%s", name, ok, err, automation.Names(got))
		}
	}
}

func TestCookiePastedFromAChat(t *testing.T) {
	site(t, false)
	link := "[www.sellthetrend.com](https://www.sellthetrend.com)"
	pasted := []automation.Cookie{{Name: sessionCookie, Value: "live", Domain: link}, {Name: "remember_web_abc", Value: "good", Domain: link}}
	for _, cookies := range [][]automation.Cookie{pasted, WithoutSession(pasted)} {
		ok, got, err := Recipe{}.Check(context.Background(), cookies)
		if !ok || err != nil || value(got, sessionCookie) != "renewed" {
			t.Fatalf("ok=%v err=%v", ok, err)
		}
		for _, cookie := range got {
			if strings.Contains(cookie.Domain, "(") {
				t.Fatalf("domain %q was not cleaned", cookie.Domain)
			}
		}
	}
	if len(WithoutSession(pasted)) != 1 {
		t.Fatal("only Remember me should be left")
	}
}

func TestCheckTellsSignedOutFromTrouble(t *testing.T) {
	dead := []automation.Cookie{{Name: sessionCookie, Value: "old"}}
	site(t, false)
	if ok, _, err := (Recipe{}).Check(context.Background(), dead); ok || err != nil {
		t.Fatalf("signed out: ok=%v err=%v", ok, err)
	}
	site(t, true)
	if ok, _, err := (Recipe{}).Check(context.Background(), dead); ok || err == nil {
		t.Fatalf("a blocked page must be an error, ok=%v err=%v", ok, err)
	}
}

func TestLoginNeverSendsThePassword(t *testing.T) {
	_, err := Recipe{}.Login(context.Background(), "user@example.com", "secret")
	if err == nil || !strings.Contains(err.Error(), "Remember me") {
		t.Fatalf("err=%v", err)
	}
}

func TestCheckGoesThroughTheAccountProxy(t *testing.T) {
	site(t, false)
	used := 0
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		used++
		if r.Header.Get("User-Agent") != "Browser A" {
			t.Errorf("user agent %q", r.Header.Get("User-Agent"))
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer proxy.Close()
	address, _ := url.Parse(proxy.URL)
	origin = "http://site.invalid"
	ctx := automation.WithProxy(automation.WithUserAgent(context.Background(), "Browser A"), address)
	if ok, _, err := (Recipe{}).Check(ctx, []automation.Cookie{{Name: sessionCookie, Value: "live"}}); !ok || err != nil || used != 1 {
		t.Fatalf("ok=%v err=%v used=%d", ok, err, used)
	}
}
