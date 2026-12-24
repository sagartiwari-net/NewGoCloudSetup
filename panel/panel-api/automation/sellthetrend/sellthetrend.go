// Package sellthetrend keeps a Sell The Trend session alive.
//
// The login form asks for a reCAPTCHA token, so the worker never submits a password there. A person signs in
// once with "Remember me" ticked and pastes the cookie. Each run opens the dashboard, which extends the
// session; when the session has ended, the site itself starts a new one from its remember_web_ cookie.
package sellthetrend

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"panel-api/automation"
)

const (
	sessionCookie  = "sell_the_trend_session"
	rememberPrefix = "remember_web_"
	defaultAgent   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36"
)

var (
	origin = "https://www.sellthetrend.com"
	client = &http.Client{
		Timeout: 30 * time.Second,
		Transport: &http.Transport{
			Proxy:               func(req *http.Request) (*url.URL, error) { return automation.Proxy(req.Context()), nil },
			TLSHandshakeTimeout: 15 * time.Second,
			ForceAttemptHTTP2:   true,
			IdleConnTimeout:     time.Minute,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}

	errSignInByHand = errors.New("signed out. The login page has a reCAPTCHA, so sign in once in a browser with Remember me ticked and paste the new cookie in the mapped account")
	errUnclear      = errors.New("the site did not answer normally, so the cookie was left as it is")
)

type Recipe struct{}

func (Recipe) PortalHost() string { return "www.sellthetrend.com" }

// HasSession tells whether these cookies can open the dashboard at all.
func HasSession(cookies []automation.Cookie) bool {
	for _, cookie := range cookies {
		if strings.TrimSpace(cookie.Value) != "" && (cookie.Name == sessionCookie || strings.HasPrefix(cookie.Name, rememberPrefix)) {
			return true
		}
	}
	return false
}

// Check opens the dashboard. Only a redirect to the login page counts as signed out; an outage or a
// Cloudflare page is an error, so a working cookie is never replaced because of it.
func (Recipe) Check(ctx context.Context, cookies []automation.Cookie) (bool, []automation.Cookie, error) {
	if !HasSession(cookies) {
		return false, nil, nil
	}
	target := origin + "/dashboard/desk"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return false, nil, err
	}
	agent := automation.UserAgent(ctx)
	if agent == "" {
		agent = defaultAgent
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
	req.Header.Set("Cookie", header(cookies))
	resp, err := client.Do(req)
	if err != nil {
		return false, nil, err
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<20))
	switch {
	case resp.StatusCode == http.StatusOK:
		return true, merge(cookies, resp.Cookies()), nil
	case resp.StatusCode == http.StatusUnauthorized, resp.StatusCode >= 300 && resp.StatusCode < 400 && toLogin(resp.Header.Get("Location")):
		return false, nil, nil
	}
	return false, nil, automation.At(errUnclear, target)
}

func (Recipe) Login(context.Context, string, string) ([]automation.Cookie, error) {
	return nil, &automation.PageError{Kind: errSignInByHand}
}

func (Recipe) Capture(_ context.Context, portal []automation.Cookie, _ string) ([]automation.Cookie, error) {
	if !HasSession(portal) {
		return nil, automation.ErrNoCookie
	}
	return portal, nil
}

func toLogin(location string) bool {
	parsed, err := url.Parse(location)
	if err != nil {
		return false
	}
	path := strings.Trim(strings.ToLower(parsed.Path), "/")
	return path == "login" || strings.HasPrefix(path, "login/") || path == "sign-in"
}

// header sends each name once. An export can hold a name twice; the www copy is the one the site uses.
func header(cookies []automation.Cookie) string {
	at := map[string]int{}
	var kept []automation.Cookie
	for _, cookie := range cookies {
		cookie.Name = strings.TrimSpace(cookie.Name)
		domain := strings.TrimPrefix(strings.ToLower(plainDomain(cookie.Domain)), ".")
		if cookie.Name == "" || cookie.Value == "" || (domain != "" && domain != "sellthetrend.com" && domain != "www.sellthetrend.com") {
			continue
		}
		if i, seen := at[cookie.Name]; seen {
			if domain == "www.sellthetrend.com" {
				kept[i] = cookie
			}
			continue
		}
		at[cookie.Name] = len(kept)
		kept = append(kept, cookie)
	}
	parts := make([]string, 0, len(kept))
	for _, cookie := range kept {
		parts = append(parts, cookie.Name+"="+cookie.Value)
	}
	return strings.Join(parts, "; ")
}

// plainDomain undoes a chat app turning the domain into a link: "[www.x.com](https://www.x.com)".
func plainDomain(domain string) string {
	domain = strings.TrimSpace(domain)
	if text, _, link := strings.Cut(domain, "]("); link {
		return strings.TrimPrefix(text, "[")
	}
	return domain
}

// WithoutSession drops the short-lived cookies, as if the session had ended. What is left is Remember me.
func WithoutSession(cookies []automation.Cookie) []automation.Cookie {
	var out []automation.Cookie
	for _, cookie := range cookies {
		if name := strings.TrimSpace(cookie.Name); name != sessionCookie && name != "PHPSESSID" && name != "XSRF-TOKEN" {
			out = append(out, cookie)
		}
	}
	return out
}

// merge puts the cookies the site just set in place of the old ones and keeps the rest.
func merge(stored []automation.Cookie, fresh []*http.Cookie) []automation.Cookie {
	replaced := map[string]bool{}
	var added []automation.Cookie
	for _, cookie := range fresh {
		if cookie.Name == "" || cookie.Value == "" || cookie.MaxAge < 0 {
			continue
		}
		replaced[cookie.Name] = true
		next := automation.Cookie{
			Domain: "www.sellthetrend.com", HostOnly: true, HTTPOnly: cookie.HttpOnly,
			Name: cookie.Name, Path: "/", Secure: cookie.Secure, Session: true, Value: cookie.Value,
		}
		if strings.TrimSpace(cookie.Domain) != "" {
			next.Domain, next.HostOnly = "."+strings.TrimPrefix(cookie.Domain, "."), false
		}
		expires := cookie.Expires
		if cookie.MaxAge > 0 {
			expires = time.Now().Add(time.Duration(cookie.MaxAge) * time.Second)
		}
		if !expires.IsZero() {
			unix := float64(expires.Unix())
			next.ExpirationDate, next.Session = &unix, false
		}
		added = append(added, next)
	}
	out := make([]automation.Cookie, 0, len(stored)+len(added))
	for _, cookie := range stored {
		if !replaced[strings.TrimSpace(cookie.Name)] {
			cookie.Domain = plainDomain(cookie.Domain)
			out = append(out, cookie)
		}
	}
	return append(out, added...)
}
