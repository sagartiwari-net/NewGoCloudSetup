package chatgpt

// Recipe refreshes a saved ChatGPT NextAuth cookie. It does not log in with a password.
// Paste the cookie in Storage (or on the linked account). Each run hits /api/auth/session
// and writes the rotated __Secure-next-auth.session-token family back.

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"panel-api/automation"
	"strings"
	"time"
)

var (
	sessionURL        = "https://chatgpt.com/api/auth/session"
	sessionRefreshURL = "https://chatgpt.com/api/auth/session?refresh=true"
	homeURL           = "https://chatgpt.com/"
	httpWait          = 25 * time.Second
	defaultUserAgent  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

type Recipe struct{}

func (Recipe) PortalHost() string { return "chatgpt.com" }

func (Recipe) Check(ctx context.Context, cookies []automation.Cookie) (bool, []automation.Cookie, error) {
	if !hasSessionToken(cookies) {
		return false, nil, nil
	}
	updated, err := refresh(ctx, cookies)
	if err != nil {
		return false, nil, err
	}
	if !hasSessionToken(updated) {
		return false, nil, automation.ErrCookieRejected
	}
	return true, updated, nil
}

func (Recipe) Login(context.Context, string, string) ([]automation.Cookie, error) {
	return nil, automation.ErrStoredCookie
}

func (Recipe) Capture(ctx context.Context, portal []automation.Cookie, _ string) ([]automation.Cookie, error) {
	if hasSessionToken(portal) {
		// Check already refreshed; keep the rotated tokens.
		return widen(portal), nil
	}
	updated, err := refresh(ctx, portal)
	if err != nil {
		return nil, err
	}
	if !hasSessionToken(updated) {
		return nil, automation.ErrCookieRejected
	}
	return updated, nil
}

func refresh(ctx context.Context, cookies []automation.Cookie) ([]automation.Cookie, error) {
	agent := strings.TrimSpace(automation.UserAgent(ctx))
	if agent == "" {
		agent = defaultUserAgent
	}
	client := &http.Client{
		Timeout: httpWait,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}
	store := cookieMap(cookies)
	// Warm Cloudflare / epoch cookies, then force a session rotation.
	if err := hit(ctx, client, agent, homeURL, store); err != nil {
		return nil, err
	}
	ok, err := hitSession(ctx, client, agent, sessionURL, store)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, automation.ErrCookieRejected
	}
	ok, err = hitSession(ctx, client, agent, sessionRefreshURL, store)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, automation.ErrCookieRejected
	}
	return widen(mergeSessionFamily(cookies, fromMap(store))), nil
}

func hitSession(ctx context.Context, client *http.Client, agent, rawURL string, store map[string]automation.Cookie) (bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", homeURL)
	req.Header.Set("Cookie", cookieHeader(store))
	resp, err := client.Do(req)
	if err != nil {
		return false, err
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	absorbSetCookie(store, resp)
	if resp.StatusCode != http.StatusOK {
		return false, nil
	}
	var payload struct {
		AccessToken string `json:"accessToken"`
		User        struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
	}
	if json.Unmarshal(body, &payload) != nil {
		return false, nil
	}
	if strings.TrimSpace(payload.AccessToken) == "" && strings.TrimSpace(payload.User.ID) == "" && strings.TrimSpace(payload.User.Email) == "" {
		return false, nil
	}
	return hasSessionToken(fromMap(store)), nil
}

func hit(ctx context.Context, client *http.Client, agent, rawURL string, store map[string]automation.Cookie) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Cookie", cookieHeader(store))
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	absorbSetCookie(store, resp)
	return nil
}

func absorbSetCookie(store map[string]automation.Cookie, resp *http.Response) {
	if resp == nil {
		return
	}
	incoming := make([]automation.Cookie, 0, len(resp.Cookies()))
	for _, hc := range resp.Cookies() {
		if hc == nil || strings.TrimSpace(hc.Name) == "" || hc.Value == "" {
			continue
		}
		domain := strings.TrimSpace(hc.Domain)
		if domain == "" {
			domain = "chatgpt.com"
		}
		path := hc.Path
		if path == "" {
			path = "/"
		}
		session := hc.Expires.IsZero() && hc.MaxAge == 0
		var exp *float64
		if !session {
			value := float64(hc.Expires.Unix())
			if hc.MaxAge > 0 {
				value = float64(time.Now().Add(time.Duration(hc.MaxAge) * time.Second).Unix())
			}
			exp = &value
		}
		incoming = append(incoming, automation.Cookie{
			Domain:         domain,
			ExpirationDate: exp,
			HostOnly:       !strings.HasPrefix(domain, "."),
			HTTPOnly:       hc.HttpOnly,
			Name:           hc.Name,
			Path:           path,
			Secure:         hc.Secure || strings.HasPrefix(hc.Name, "__Secure-") || strings.HasPrefix(hc.Name, "__Host-"),
			Session:        session,
			Value:          hc.Value,
		})
	}
	if len(incoming) == 0 {
		return
	}
	merged := mergeSessionFamily(fromMap(store), incoming)
	for k := range store {
		delete(store, k)
	}
	for _, cookie := range merged {
		store[cookie.Name] = cookie
	}
}

func mergeSessionFamily(stored, live []automation.Cookie) []automation.Cookie {
	liveHasSession := hasSessionToken(live)
	out := make([]automation.Cookie, 0, len(stored)+len(live))
	seen := map[string]struct{}{}
	add := func(batch []automation.Cookie, skipOldSession bool) {
		for _, cookie := range batch {
			name := strings.TrimSpace(cookie.Name)
			if name == "" || cookie.Value == "" {
				continue
			}
			if skipOldSession && isSessionTokenName(name) {
				continue
			}
			key := strings.ToLower(name)
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, cookie)
		}
	}
	add(live, false)
	add(stored, liveHasSession)
	return out
}

func cookieMap(cookies []automation.Cookie) map[string]automation.Cookie {
	out := map[string]automation.Cookie{}
	for _, cookie := range cookies {
		name := strings.TrimSpace(cookie.Name)
		if name == "" || cookie.Value == "" {
			continue
		}
		out[name] = cookie
	}
	return out
}

func fromMap(store map[string]automation.Cookie) []automation.Cookie {
	out := make([]automation.Cookie, 0, len(store))
	for _, cookie := range store {
		out = append(out, cookie)
	}
	return out
}

func cookieHeader(store map[string]automation.Cookie) string {
	parts := make([]string, 0, len(store))
	for _, cookie := range store {
		name := strings.TrimSpace(cookie.Name)
		if name == "" || cookie.Value == "" {
			continue
		}
		parts = append(parts, name+"="+cookie.Value)
	}
	return strings.Join(parts, "; ")
}

func widen(cookies []automation.Cookie) []automation.Cookie {
	out := make([]automation.Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		host := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cookie.Domain)), ".")
		if host == "" || host == "chatgpt.com" || strings.HasSuffix(host, ".chatgpt.com") || host == "chat.openai.com" || strings.HasSuffix(host, ".openai.com") {
			cookie.Domain = ".chatgpt.com"
			cookie.HostOnly = false
			if cookie.Path == "" {
				cookie.Path = "/"
			}
			if isSessionTokenName(cookie.Name) || strings.HasPrefix(cookie.Name, "__Secure-") || strings.HasPrefix(cookie.Name, "__Host-") {
				cookie.Secure = true
			}
		}
		out = append(out, cookie)
	}
	return out
}

func isSessionTokenName(name string) bool {
	name = strings.TrimSpace(name)
	if name == "__Secure-next-auth.session-token" {
		return true
	}
	return strings.HasPrefix(name, "__Secure-next-auth.session-token.")
}

func hasSessionToken(cookies []automation.Cookie) bool {
	for _, cookie := range cookies {
		if isSessionTokenName(cookie.Name) && strings.TrimSpace(cookie.Value) != "" {
			return true
		}
	}
	return false
}
