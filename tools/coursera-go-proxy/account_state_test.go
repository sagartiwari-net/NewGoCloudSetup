package main

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

type answers func(*http.Request) *http.Response

func (f answers) RoundTrip(r *http.Request) (*http.Response, error) { return f(r), nil }

func TestRenewedLoginStaysWithItsAccount(t *testing.T) {
	const a, b = "CAUTH=saved-a; x=1", "CAUTH=saved-b"
	renew := http.Header{"Set-Cookie": {"CAUTH=renewed-a; Path=/; HttpOnly"}}
	stA, stB, guest := accountStateFor(9001, a), accountStateFor(9002, b), accountStateFor(0, "")
	if !absorbUpstreamSetCookies(stA, renew, 200) || absorbUpstreamSetCookies(guest, renew, 200) {
		t.Fatal("only a real account keeps a renewed login")
	}
	if got := applyLocalCookieOverlay(accountStateFor(9001, a), a); !strings.Contains(got, "CAUTH=renewed-a") || !strings.Contains(got, "x=1") {
		t.Fatal("account A lost its renewed login")
	}
	if applyLocalCookieOverlay(stB, b) != b || applyLocalCookieOverlay(guest, "") != "" {
		t.Fatal("A's login reached someone else")
	}
	captureAPICredentials(stA, []byte(`{"apiToken":"tok-a","userId":"7"}`))
	for st, want := range map[accountState]string{stA: "tok-a", stB: "", guest: ""} {
		req, _ := http.NewRequest("GET", "https://www.coursera.org/api/v1/x", nil)
		ensureAPIAuthHeaders(st, req)
		if req.Header.Get("X-API-TOKEN") != want {
			t.Fatalf("account %d got token %q", st.id, req.Header.Get("X-API-TOKEN"))
		}
	}

	// A new cookie saved in the panel wins, also over a late answer to the old one.
	const fresh = "CAUTH=saved-again"
	stNew := accountStateFor(9001, fresh)
	absorbUpstreamSetCookies(stA, renew, 200)
	if got := applyLocalCookieOverlay(stNew, fresh); got != fresh {
		t.Fatal("an old login replaced the newly saved cookie")
	}
}

func TestRetryKeepsCookieFromOtherHosts(t *testing.T) {
	was := httpClient.Transport
	defer func() { httpClient.Transport = was }()
	calls := 0
	httpClient.Transport = answers(func(r *http.Request) *http.Response {
		calls++
		if r.Header.Get("Cookie") != "" {
			t.Error("the account cookie was sent to another company")
		}
		status := 429
		if calls > 1 {
			status = 200
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}
	})
	req, _ := http.NewRequest("GET", "https://js.stripe.com/v3", nil)
	if resp, err := doUpstreamWith429Retry(accountStateFor(9003, "CAUTH=c"), req, "CAUTH=c"); err != nil || resp.StatusCode != 200 || calls != 2 {
		t.Fatal(err, calls)
	}
}

func TestSavedExportIsRecognisedAgain(t *testing.T) {
	var parts []string
	for _, n := range strings.Split("abcdefghijklmnop", "") {
		parts = append(parts, `{"name":"`+n+`","value":"1","domain":".coursera.org"}`)
	}
	export := "[" + strings.Join(parts, ",") + "]"
	first := accountStateFor(9004, parseCookieFromDB(export))
	for range 30 {
		if accountStateFor(9004, parseCookieFromDB(export)) != first {
			t.Fatal("the same saved cookie looked like a new one")
		}
	}
}
