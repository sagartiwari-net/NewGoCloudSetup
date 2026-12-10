package chatgpt

// Recipe refreshes a saved ChatGPT NextAuth cookie first via /api/auth/session.
// If the cookie is logged out / expired and email+password are saved on the credential,
// Login() performs a pure-HTTP OpenAI OAuth + Sentinel password login and returns fresh cookies.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"panel-api/automation"
	"strings"
	"time"
)

var (
	sessionURL        = "https://chatgpt.com/api/auth/session"
	sessionRefreshURL = "https://chatgpt.com/api/auth/session?refresh=true"
	homeURL           = "https://chatgpt.com/"
	csrfURL           = "https://chatgpt.com/api/auth/csrf"
	signinURL         = "https://chatgpt.com/api/auth/signin/openai"
	sentinelURL       = "https://sentinel.openai.com/backend-api/sentinel/req"
	authContinueURL   = "https://auth.openai.com/api/accounts/authorize/continue"
	authPasswordPage  = "https://auth.openai.com/log-in/password"
	authPasswordURL   = "https://auth.openai.com/api/accounts/password/verify"
	httpWait          = 25 * time.Second
	defaultUserAgent  = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

type Recipe struct{}

type loginEmailKey struct{}

// WithLoginEmail pins the OpenAI account that automation expects (credential username when it is an email).
func WithLoginEmail(ctx context.Context, email string) context.Context {
	email = strings.TrimSpace(strings.ToLower(email))
	if email == "" || !strings.Contains(email, "@") {
		return ctx
	}
	return context.WithValue(ctx, loginEmailKey{}, email)
}

func loginEmailFrom(ctx context.Context) string {
	v, _ := ctx.Value(loginEmailKey{}).(string)
	return v
}

func (Recipe) PortalHost() string { return "chatgpt.com" }

func (Recipe) Check(ctx context.Context, cookies []automation.Cookie) (bool, []automation.Cookie, error) {
	if !hasSessionToken(cookies) {
		return false, nil, nil
	}
	updated, err := refresh(ctx, cookies)
	if err != nil {
		if errors.Is(err, automation.ErrCookieRejected) {
			// Cookie expired/logged out -> return false, nil so automation.go falls back to Login()
			return false, nil, nil
		}
		return false, nil, err
	}
	if !hasSessionToken(updated) {
		return false, nil, nil
	}
	if ok, _ := probePortalSession(ctx, updated); !ok {
		return false, nil, nil
	}
	return true, updated, nil
}

func (Recipe) Login(ctx context.Context, email, password string) ([]automation.Cookie, error) {
	email = strings.TrimSpace(email)
	password = strings.TrimSpace(password)
	if email == "" || password == "" {
		return nil, automation.ErrStoredCookie
	}
	agent := strings.TrimSpace(automation.UserAgent(ctx))
	if agent == "" {
		agent = defaultUserAgent
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	client := &http.Client{
		Timeout: httpWait,
		Jar:     jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 12 {
				return http.ErrUseLastResponse
			}
			req.Header.Set("User-Agent", agent)
			return nil
		},
	}

	doJSON := func(method, rawURL string, body []byte, contentType, origin, referer, sentinelToken string) (int, []byte, error) {
		var rdr io.Reader
		if len(body) > 0 {
			rdr = bytes.NewReader(body)
		}
		req, err := http.NewRequestWithContext(ctx, method, rawURL, rdr)
		if err != nil {
			return 0, nil, err
		}
		req.Header.Set("User-Agent", agent)
		req.Header.Set("Accept", "*/*")
		req.Header.Set("Accept-Language", "en-US,en;q=0.9")
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		if origin != "" {
			req.Header.Set("Origin", origin)
		}
		if referer != "" {
			req.Header.Set("Referer", referer)
		}
		if sentinelToken != "" {
			req.Header.Set("openai-sentinel-token", sentinelToken)
		}
		resp, err := client.Do(req)
		if err != nil {
			return 0, nil, err
		}
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
		resp.Body.Close()
		return resp.StatusCode, b, nil
	}

	// 1. CSRF token
	st, b, err := doJSON(http.MethodGet, csrfURL, nil, "", "", homeURL, "")
	if err != nil || st != http.StatusOK {
		return nil, fmt.Errorf("chatgpt csrf failed (status=%d): %v", st, err)
	}
	var csrfRes struct {
		CSRFToken string `json:"csrfToken"`
	}
	if json.Unmarshal(b, &csrfRes) != nil || strings.TrimSpace(csrfRes.CSRFToken) == "" {
		return nil, fmt.Errorf("chatgpt csrf token missing")
	}

	// 2. Start OAuth signin -> auth.openai.com authorize URL
	form := url.Values{
		"callbackUrl": {homeURL},
		"csrfToken":   {csrfRes.CSRFToken},
		"json":        {"true"},
	}.Encode()
	st, b, err = doJSON(http.MethodPost, signinURL, []byte(form), "application/x-www-form-urlencoded", "https://chatgpt.com", homeURL, "")
	if err != nil || st != http.StatusOK {
		return nil, fmt.Errorf("chatgpt signin init failed (status=%d): %v", st, err)
	}
	var signinRes struct {
		URL string `json:"url"`
	}
	if json.Unmarshal(b, &signinRes) != nil || strings.TrimSpace(signinRes.URL) == "" {
		return nil, fmt.Errorf("chatgpt authorize url missing")
	}

	// 3. Follow authorize URL to establish auth.openai.com session + oai-did
	st, _, err = doJSON(http.MethodGet, signinRes.URL, nil, "", "", homeURL, "")
	if err != nil || st >= 400 {
		return nil, fmt.Errorf("chatgpt authorize page failed (status=%d): %v", st, err)
	}

	// Extract oai-did from auth.openai.com or chatgpt.com cookies
	did := ""
	for _, rawU := range []string{"https://auth.openai.com/", "https://chatgpt.com/"} {
		if pu, perr := url.Parse(rawU); perr == nil {
			for _, c := range jar.Cookies(pu) {
				if c.Name == "oai-did" && strings.TrimSpace(c.Value) != "" {
					did = strings.TrimSpace(c.Value)
					break
				}
			}
		}
		if did != "" {
			break
		}
	}
	if did == "" {
		did = fmt.Sprintf("oai-%d", time.Now().UnixNano())
	}

	getSentinel := func(flow string) (string, error) {
		p, _ := json.Marshal(map[string]string{"p": "", "id": did, "flow": flow})
		sst, sb, serr := doJSON(http.MethodPost, sentinelURL, p, "text/plain;charset=UTF-8", "https://sentinel.openai.com", "https://sentinel.openai.com/backend-api/sentinel/frame.html", "")
		if serr != nil || sst != http.StatusOK {
			return "", fmt.Errorf("sentinel %s failed (status=%d): %v", flow, sst, serr)
		}
		var sres struct {
			Token string `json:"token"`
		}
		if json.Unmarshal(sb, &sres) != nil || sres.Token == "" {
			return "", fmt.Errorf("sentinel %s token empty", flow)
		}
		hdr, _ := json.Marshal(map[string]string{"p": "", "t": "", "c": sres.Token, "id": did, "flow": flow})
		return string(hdr), nil
	}

	// 4. Submit email with Sentinel token
	s1, err := getSentinel("authorize_continue")
	if err != nil {
		return nil, err
	}
	emailBody, _ := json.Marshal(map[string]any{
		"username": map[string]string{"value": email, "kind": "email"},
	})
	st, b, err = doJSON(http.MethodPost, authContinueURL, emailBody, "application/json", "https://auth.openai.com", "https://auth.openai.com/log-in", s1)
	if err != nil || st != http.StatusOK {
		return nil, fmt.Errorf("chatgpt email continue failed (status=%d): %v", st, err)
	}

	// 5. Visit /log-in/password + verify password with Sentinel token
	_, _, _ = doJSON(http.MethodGet, authPasswordPage, nil, "", "", "https://auth.openai.com/log-in", "")
	s2, err := getSentinel("password_verify")
	if err != nil {
		return nil, err
	}
	pwBody, _ := json.Marshal(map[string]string{"password": password})
	st, b, err = doJSON(http.MethodPost, authPasswordURL, pwBody, "application/json", "https://auth.openai.com", authPasswordPage, s2)
	if err != nil || st != http.StatusOK {
		return nil, fmt.Errorf("chatgpt password login failed (status=%d)", st)
	}
	var pwRes struct {
		ContinueURL string `json:"continue_url"`
	}
	if json.Unmarshal(b, &pwRes) != nil || strings.TrimSpace(pwRes.ContinueURL) == "" {
		return nil, fmt.Errorf("chatgpt login missing continue_url")
	}

	// 6. Follow OAuth callback to chatgpt.com
	st, _, err = doJSON(http.MethodGet, pwRes.ContinueURL, nil, "", "", authPasswordPage, "")
	if err != nil || st >= 400 {
		return nil, fmt.Errorf("chatgpt callback failed (status=%d): %v", st, err)
	}

	// 7. Verify /api/auth/session
	st, b, err = doJSON(http.MethodGet, sessionURL, nil, "", "", homeURL, "")
	if err != nil || st != http.StatusOK {
		return nil, fmt.Errorf("chatgpt session verify failed (status=%d): %v", st, err)
	}
	var sessPayload struct {
		AccessToken string `json:"accessToken"`
		User        struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
	}
	if json.Unmarshal(b, &sessPayload) != nil || (strings.TrimSpace(sessPayload.AccessToken) == "" && strings.TrimSpace(sessPayload.User.ID) == "") {
		return nil, automation.ErrCookieRejected
	}

	// 8. Export chatgpt.com cookies from jar
	uChat, _ := url.Parse(homeURL)
	jarCookies := jar.Cookies(uChat)
	out := make([]automation.Cookie, 0, len(jarCookies))
	for _, hc := range jarCookies {
		if hc == nil || strings.TrimSpace(hc.Name) == "" || hc.Value == "" {
			continue
		}
		out = append(out, automation.Cookie{
			Domain:   ".chatgpt.com",
			HostOnly: false,
			HTTPOnly: strings.HasPrefix(hc.Name, "__Secure-") || strings.HasPrefix(hc.Name, "__Host-") || hc.Name == "__cf_bm" || hc.Name == "_cfuvid" || hc.Name == "__cflb",
			Name:     hc.Name,
			Path:     "/",
			Secure:   true,
			Session:  false,
			Value:    hc.Value,
		})
	}
	if !hasSessionToken(out) {
		return nil, automation.ErrCookieRejected
	}
	return widen(out), nil
}

func (Recipe) Capture(ctx context.Context, portal []automation.Cookie, _ string) ([]automation.Cookie, error) {
	out := portal
	if !hasSessionToken(out) {
		updated, err := refresh(ctx, portal)
		if err != nil {
			return nil, err
		}
		if !hasSessionToken(updated) {
			return nil, automation.ErrCookieRejected
		}
		out = updated
	} else {
		out = widen(portal)
	}
	if ok, _ := probePortalSession(ctx, out); !ok {
		return nil, automation.ErrLoginPage
	}
	return out, nil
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
	text := string(body)
	if resp.StatusCode == http.StatusUnauthorized {
		return false, nil
	}
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if resp.StatusCode == http.StatusForbidden && strings.Contains(ct, "json") {
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		return false, nil
	}
	if !sessionBodyOK(text) {
		return false, nil
	}
	var payload struct {
		AccessToken string `json:"accessToken"`
		User        struct {
			ID    string `json:"id"`
			Email string `json:"email"`
		} `json:"user"`
	}
	_ = json.Unmarshal(body, &payload)
	if want := loginEmailFrom(ctx); want != "" {
		got := strings.TrimSpace(strings.ToLower(payload.User.Email))
		if got != "" && got != want {
			return false, nil
		}
	}
	return hasSessionToken(fromMap(store)), nil
}

// probePortalSession mirrors tools/chatgpt-go-proxy session probing: dead cookies can still refresh on paper.
func probePortalSession(ctx context.Context, cookies []automation.Cookie) (bool, string) {
	if !hasSessionToken(cookies) {
		return false, "no_session_token"
	}
	agent := strings.TrimSpace(automation.UserAgent(ctx))
	if agent == "" {
		agent = defaultUserAgent
	}
	client := &http.Client{Timeout: httpWait}
	store := cookieMap(cookies)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sessionURL, nil)
	if err != nil {
		return false, "build_request"
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", homeURL)
	req.Header.Set("Cookie", cookieHeader(store))
	resp, err := client.Do(req)
	if err != nil {
		return false, "dial:" + err.Error()
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	text := string(body)
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if sessionBodyOK(text) {
		var payload struct {
			User struct {
				Email string `json:"email"`
			} `json:"user"`
		}
		_ = json.Unmarshal(body, &payload)
		if want := loginEmailFrom(ctx); want != "" {
			got := strings.TrimSpace(strings.ToLower(payload.User.Email))
			if got != "" && got != want {
				return false, "email_mismatch"
			}
		}
		return true, "ok"
	}
	if sessionBodyLoggedOut(text) || resp.StatusCode == http.StatusUnauthorized {
		return false, "logged_out"
	}
	if resp.StatusCode == http.StatusForbidden && strings.Contains(ct, "json") {
		return false, "logged_out_403"
	}
	return false, "no_access_token"
}

func sessionBodyLoggedOut(text string) bool {
	t := strings.TrimSpace(text)
	return t == "" || t == "{}" ||
		strings.Contains(text, `"user":null`) ||
		strings.Contains(text, `"user": null`) ||
		strings.Contains(text, `"accessToken":null`) ||
		strings.Contains(text, `"accessToken": null`)
}

func sessionBodyOK(text string) bool {
	if sessionBodyLoggedOut(text) {
		return false
	}
	// Match chatgpt-go-proxy: only a real JWT session counts (not merely the key name in HTML/JS).
	if strings.Contains(text, `"accessToken":"ey`) || strings.Contains(text, `"accessToken": "ey`) {
		return true
	}
	if strings.Contains(text, `"user":{`) || strings.Contains(text, `"user": {`) {
		return true
	}
	return false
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
