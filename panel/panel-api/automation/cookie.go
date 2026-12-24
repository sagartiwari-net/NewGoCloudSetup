package automation

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type userAgentKey struct{}

// WithUserAgent carries the browser string that created a saved cookie.
func WithUserAgent(ctx context.Context, userAgent string) context.Context {
	return context.WithValue(ctx, userAgentKey{}, strings.TrimSpace(userAgent))
}

// UserAgent is the browser string stored with the cookie. Empty means it was not set.
func UserAgent(ctx context.Context) string {
	value, _ := ctx.Value(userAgentKey{}).(string)
	return strings.TrimSpace(value)
}

type proxyKey struct{}

// WithProxy carries the proxy the account's customers go through, so the site sees one address.
func WithProxy(ctx context.Context, proxy *url.URL) context.Context {
	return context.WithValue(ctx, proxyKey{}, proxy)
}

// Proxy is nil when the account has none.
func Proxy(ctx context.Context) *url.URL {
	proxy, _ := ctx.Value(proxyKey{}).(*url.URL)
	return proxy
}

// Cookie is the Chrome-export shape the recloud proxies already accept.
type Cookie struct {
	Domain         string   `json:"domain"`
	ExpirationDate *float64 `json:"expirationDate,omitempty"`
	HostOnly       bool     `json:"hostOnly"`
	HTTPOnly       bool     `json:"httpOnly"`
	Name           string   `json:"name"`
	Path           string   `json:"path"`
	SameSite       *string  `json:"sameSite"`
	Secure         bool     `json:"secure"`
	Session        bool     `json:"session"`
	StoreID        *string  `json:"storeId"`
	Value          string   `json:"value"`
}

// UserAgentFromCookie reads the browser string stored beside the cookies.
// The paste is one JSON object: {"userAgent":"...","cookies":[...]}.
func UserAgentFromCookie(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !strings.HasPrefix(raw, "{") {
		return ""
	}
	var wrapped struct {
		UserAgent  string `json:"userAgent"`
		UserAgent2 string `json:"user_agent"`
	}
	if json.Unmarshal([]byte(raw), &wrapped) != nil {
		return ""
	}
	if strings.TrimSpace(wrapped.UserAgent) != "" {
		return strings.TrimSpace(wrapped.UserAgent)
	}
	return strings.TrimSpace(wrapped.UserAgent2)
}

// CookiesWithUserAgent keeps the browser string inside the same JSON as the cookies.
func CookiesWithUserAgent(cookies []Cookie, userAgent string) (string, error) {
	encoded, err := CookiesToJSON(cookies)
	if err != nil {
		return "", err
	}
	var cleaned []Cookie
	if json.Unmarshal([]byte(encoded), &cleaned) != nil {
		return "", ErrLoginPage
	}
	raw, err := json.Marshal(map[string]any{
		"userAgent": strings.TrimSpace(userAgent),
		"cookies":   cleaned,
	})
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func CookiesToJSON(cookies []Cookie) (string, error) {
	cleaned := make([]Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		cookie.Name = strings.TrimSpace(cookie.Name)
		if cookie.Name == "" || cookie.Value == "" {
			continue
		}
		if strings.TrimSpace(cookie.Path) == "" {
			cookie.Path = "/"
		}
		cleaned = append(cleaned, cookie)
	}
	if len(cleaned) == 0 {
		return "", ErrLoginPage
	}
	raw, err := json.Marshal(cleaned)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func ParseStoredCookies(raw string) []Cookie {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if cookies := cookiesFromJSON(raw); len(cookies) > 0 {
		return cookies
	}
	if start := strings.Index(raw, "["); start >= 0 {
		if end := strings.LastIndex(raw, "]"); end > start {
			if cookies := cookiesFromJSON(raw[start : end+1]); len(cookies) > 0 {
				return cookies
			}
		}
	}
	return headerCookies(raw)
}

func cookiesFromJSON(raw string) []Cookie {
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "[") {
		var cookies []Cookie
		if json.Unmarshal([]byte(raw), &cookies) == nil {
			return dropEmptyCookies(cookies)
		}
	}
	if strings.HasPrefix(raw, "{") {
		var wrapped struct {
			Cookies []Cookie `json:"cookies"`
			Storage struct {
				LocalStorage map[string]string `json:"localStorage"`
			} `json:"storage"`
		}
		if json.Unmarshal([]byte(raw), &wrapped) == nil && len(wrapped.Cookies) > 0 {
			out := dropEmptyCookies(wrapped.Cookies)
			// Zik Document moves JWT into storage.localStorage.access — put it back
			// as a synthetic cookie so Check/Login round-trips still see "access".
			if access := strings.TrimSpace(wrapped.Storage.LocalStorage["access"]); access != "" && valueOfCookies(out, "access") == "" {
				out = append(out, Cookie{
					Name: "access", Value: access, Domain: "app.zikanalytics.com",
					HostOnly: true, Path: "/", Session: true,
				})
			}
			return out
		}
	}
	return nil
}

func valueOfCookies(cookies []Cookie, name string) string {
	for _, cookie := range cookies {
		if cookie.Name == name && strings.TrimSpace(cookie.Value) != "" {
			return cookie.Value
		}
	}
	return ""
}

func dropEmptyCookies(cookies []Cookie) []Cookie {
	out := make([]Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		if strings.TrimSpace(cookie.Name) == "" || cookie.Value == "" {
			continue
		}
		out = append(out, cookie)
	}
	return out
}

func headerCookies(raw string) []Cookie {
	var out []Cookie
	for _, part := range strings.Split(raw, ";") {
		name, value, ok := strings.Cut(strings.TrimSpace(part), "=")
		name = strings.TrimSpace(name)
		if !ok || name == "" || value == "" {
			continue
		}
		out = append(out, Cookie{Name: name, Value: value, Path: "/", HostOnly: true})
	}
	return out
}

func MergeCookieSets(stored, live []Cookie) []Cookie {
	seen := map[string]struct{}{}
	out := make([]Cookie, 0, len(stored)+len(live))
	add := func(batch []Cookie) {
		for _, cookie := range batch {
			if strings.TrimSpace(cookie.Name) == "" || cookie.Value == "" {
				continue
			}
			key := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(cookie.Domain), ".")) + "|" + cookie.Name + "|" + cookie.Path
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, cookie)
		}
	}
	add(live)
	add(stored)
	return out
}

func SeedCookieJar(jar http.CookieJar, cookies []Cookie, fallbackDomain string) {
	byURL := map[string][]*http.Cookie{}
	for _, cookie := range cookies {
		if strings.TrimSpace(cookie.Name) == "" || cookie.Value == "" {
			continue
		}
		domain := strings.TrimSpace(cookie.Domain)
		if domain == "" {
			domain = fallbackDomain
		}
		host := strings.TrimPrefix(domain, ".")
		path := cookie.Path
		if path == "" {
			path = "/"
		}
		hc := &http.Cookie{
			Name:     cookie.Name,
			Value:    cookie.Value,
			Path:     path,
			HttpOnly: cookie.HTTPOnly,
			Secure:   cookie.Secure,
		}
		if !cookie.HostOnly && net.ParseIP(host) == nil {
			hc.Domain = domain
		}
		if cookie.ExpirationDate != nil && *cookie.ExpirationDate > 0 {
			hc.Expires = time.Unix(int64(*cookie.ExpirationDate), 0)
		}
		raw := "https://" + host + path
		byURL[raw] = append(byURL[raw], hc)
	}
	for raw, list := range byURL {
		parsed, err := url.Parse(raw)
		if err != nil {
			continue
		}
		jar.SetCookies(parsed, list)
	}
}

func httpCookieToJSON(cookie *http.Cookie, fallbackHost string) Cookie {
	domain := cookie.Domain
	if domain == "" {
		domain = fallbackHost
	}
	hostOnly := !strings.HasPrefix(domain, ".")
	session := cookie.Expires.IsZero()
	var exp *float64
	if !session {
		value := float64(cookie.Expires.Unix())
		exp = &value
	}
	path := cookie.Path
	if path == "" {
		path = "/"
	}
	return Cookie{
		Domain:         domain,
		ExpirationDate: exp,
		HostOnly:       hostOnly,
		HTTPOnly:       cookie.HttpOnly,
		Name:           cookie.Name,
		Path:           path,
		Secure:         cookie.Secure,
		Session:        session,
		Value:          cookie.Value,
	}
}

func JarCookies(jar http.CookieJar, rawURLs []string) []Cookie {
	seen := map[string]struct{}{}
	var out []Cookie
	for _, raw := range rawURLs {
		parsed, err := url.Parse(raw)
		if err != nil {
			continue
		}
		for _, cookie := range jar.Cookies(parsed) {
			if cookie.Name == "" {
				continue
			}
			key := cookie.Name + "|" + cookie.Domain + "|" + cookie.Path
			if _, ok := seen[key]; ok {
				continue
			}
			seen[key] = struct{}{}
			out = append(out, httpCookieToJSON(cookie, parsed.Host))
		}
	}
	return out
}

func CookieValues(cookies []Cookie) []string {
	values := make([]string, 0, len(cookies))
	for _, cookie := range cookies {
		if cookie.Value != "" {
			values = append(values, cookie.Value)
		}
	}
	return values
}
