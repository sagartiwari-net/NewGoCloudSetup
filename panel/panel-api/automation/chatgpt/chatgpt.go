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
	"log"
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
	authContinueURL      = "https://auth.openai.com/api/accounts/authorize/continue"
	authPasswordPage     = "https://auth.openai.com/log-in/password"
	authPasswordURL      = "https://auth.openai.com/api/accounts/password/verify"
	authMFAIssueURL      = "https://auth.openai.com/api/accounts/mfa/issue_challenge"
	authMFAVerifyURL     = "https://auth.openai.com/api/accounts/mfa/verify"
	authWorkspaceURL     = "https://auth.openai.com/api/accounts/workspace/select"
	authOrganizationURL  = "https://auth.openai.com/api/accounts/organization/select"
	httpWait          = 60 * time.Second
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

type loginTOTPKey struct{}

// WithLoginTOTP gives Login() the account's authenticator key so it can answer the 2FA step itself.
func WithLoginTOTP(ctx context.Context, secret string) context.Context {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return ctx
	}
	return context.WithValue(ctx, loginTOTPKey{}, secret)
}

func loginTOTPFrom(ctx context.Context) string {
	v, _ := ctx.Value(loginTOTPKey{}).(string)
	return v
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
		Page        struct {
			Type    string         `json:"type"`
			Payload map[string]any `json:"payload"`
		} `json:"page"`
	}
	if json.Unmarshal(b, &pwRes) != nil || strings.TrimSpace(pwRes.ContinueURL) == "" {
		return nil, fmt.Errorf("chatgpt login missing continue_url")
	}

	// 5b. Two-factor step: answer it with a fresh authenticator code when a key is saved.
	if strings.Contains(pwRes.Page.Type, "mfa") || strings.Contains(pwRes.ContinueURL, "mfa") {
		secret := loginTOTPFrom(ctx)
		if secret == "" {
			return nil, ErrMFARequired
		}
		next, merr := answerMFA(ctx, secret, pwRes.ContinueURL, pwRes.Page.Payload, doJSON, getSentinel)
		if merr != nil {
			return nil, merr
		}
		pwRes.ContinueURL = next
	}

	// 5c. Workspace chooser: OpenAI shows this when the account belongs to multiple orgs.
	// Pick "personal" workspace, or the first one. If selection fails, follow continue_url
	// directly and let OpenAI auto-select via redirect.
	if pwRes.Page.Type == "workspace" {
		wsURL, wsErr := chooseWorkspace(pwRes.ContinueURL, pwRes.Page.Payload, "", doJSON, getSentinel)
		if wsErr != nil {
			log.Printf("[chatgpt] workspace selection failed, following continue_url directly: %v", wsErr)
		}
		if wsErr == nil && wsURL != "" {
			pwRes.ContinueURL = wsURL
		}
	}

	// 6. Follow OAuth callback to chatgpt.com
	log.Printf("[chatgpt] following continue_url (page_type=%s)", pwRes.Page.Type)
	st, _, err = doJSON(http.MethodGet, pwRes.ContinueURL, nil, "", "", authPasswordPage, "")
	if err != nil || st >= 400 {
		return nil, fmt.Errorf("chatgpt callback failed (status=%d): %v", st, err)
	}
	log.Printf("[chatgpt] callback status=%d", st)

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
		log.Printf("[chatgpt] session verify empty: accessToken=%v userID=%v bodyLen=%d", sessPayload.AccessToken != "", sessPayload.User.ID != "", len(b))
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
// ProbeSession checks whether the given ChatGPT cookies still represent a valid, logged-in session.
func ProbeSession(ctx context.Context, cookies []automation.Cookie) (bool, string) {
	return probePortalSession(ctx, cookies)
}

func probePortalSession(ctx context.Context, cookies []automation.Cookie) (bool, string) {
	if !hasSessionToken(cookies) {
		return false, "no_session_token"
	}
	// The _account cookie carries the active workspace. "personal" means
	// the free personal workspace; reject so Login re-runs and picks a
	// non-personal (paid) workspace instead.
	for _, c := range cookies {
		if c.Name == "_account" {
			if strings.EqualFold(strings.TrimSpace(c.Value), "personal") {
				log.Printf("[chatgpt] rejecting personal workspace cookie, forcing re-login")
				return false, "personal_workspace"
			}
			log.Printf("[chatgpt] probe _account=%s", c.Value)
		}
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
			AccountPlan struct {
				PlanType string `json:"plan_type"`
			} `json:"account_plan"`
		}
		_ = json.Unmarshal(body, &payload)
		if want := loginEmailFrom(ctx); want != "" {
			got := strings.TrimSpace(strings.ToLower(payload.User.Email))
			if got != "" && got != want {
				return false, "email_mismatch"
			}
		}
		// Reject sessions on the free plan — the account has a paid workspace
		// and we want the login flow to re-run and pick that one.
		plan := strings.ToLower(strings.TrimSpace(payload.AccountPlan.PlanType))
		// Search for plan/account/workspace keywords in body to find the actual field.
		for _, kw := range []string{"plan_type", "plan\":", "account_id", "workspace", "chatgpt_plan", "is_plus", "is_pro", "is_free"} {
			if idx := strings.Index(text, kw); idx >= 0 {
				start := idx - 20
				if start < 0 {
					start = 0
				}
				end := idx + 100
				if end > len(text) {
					end = len(text)
				}
				log.Printf("[chatgpt] body has %s: ...%s...", kw, text[start:end])
			}
		}
		log.Printf("[chatgpt] session ok email=%s plan=%q bodyLen=%d", payload.User.Email, plan, len(body))
		if plan == "free" || strings.Contains(plan, "free") {
			log.Printf("[chatgpt] rejecting free-plan session, forcing re-login")
			return false, "free_plan"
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

// ErrMFARequired: OpenAI asked for a 2FA code but the credential has no authenticator key saved.
var ErrMFARequired = errors.New("chatgpt asked for a 2FA code but no authenticator key is saved on the credential")

type jsonCaller func(method, rawURL string, body []byte, contentType, origin, referer, sentinelToken string) (int, []byte, error)
type sentinelFn func(flow string) (string, error)

func answerMFA(ctx context.Context, secret, continueURL string, payload map[string]any, doJSON jsonCaller, getSentinel sentinelFn) (string, error) {
	factorID := ""
	// Look for the TOTP factor in the payload's "factors" array first.
	if factors, ok := payload["factors"].([]any); ok {
		for _, f := range factors {
			fm, ok := f.(map[string]any)
			if !ok {
				continue
			}
			ft, _ := fm["factor_type"].(string)
			fid, _ := fm["id"].(string)
			if ft == "totp" && fid != "" {
				factorID = fid
				break
			}
		}
	}
	// Fall back to top-level keys.
	if factorID == "" {
		for _, k := range []string{"factor_id", "id"} {
			if v, ok := payload[k].(string); ok && v != "" {
				factorID = v
				break
			}
		}
	}
	// Fall back to URL path.
	if factorID == "" {
		if u, err := url.Parse(continueURL); err == nil {
			parts := strings.Split(strings.Trim(u.Path, "/"), "/")
			if n := len(parts); n > 1 && strings.Contains(parts[n-2], "mfa") {
				factorID = parts[n-1]
			}
		}
	}
	// Sentinel token with the "authorize_continue" flow — the same flow used for email/password steps.
	var sentinelToken string
	if getSentinel != nil {
		sentinelToken, _ = getSentinel("authorize_continue")
	}

	// Ask OpenAI to open the challenge (harmless if it is already open).
	issue, _ := json.Marshal(map[string]any{"id": factorID, "type": "totp", "force_fresh_challenge": false})
	_, _, _ = doJSON(http.MethodPost, authMFAIssueURL, issue, "application/json", "https://auth.openai.com", continueURL, sentinelToken)

	// A code is valid for 30 s; if we are within 2 s of the switch, wait for the next one.
	if automation.TOTPSecondsLeft(time.Now()) <= 2 {
		select {
		case <-time.After(3 * time.Second):
		case <-ctx.Done():
			return "", ctx.Err()
		}
	}
	code, err := automation.TOTP(secret, time.Now())
	if err != nil {
		return "", fmt.Errorf("chatgpt 2FA key is not valid: %w", err)
	}

	// Verify the TOTP code. The sentinel flow must be "authorize_continue" (not "mfa_verify").
	body, _ := json.Marshal(map[string]string{"id": factorID, "type": "totp", "code": code})
	st, rb, err := doJSON(http.MethodPost, authMFAVerifyURL, body, "application/json", "https://auth.openai.com", continueURL, sentinelToken)
	if err != nil || st != http.StatusOK {
		detail := ""
		if len(rb) > 0 && len(rb) < 500 {
			detail = " body=" + string(rb)
		}
		return "", fmt.Errorf("chatgpt 2FA code was rejected (status=%d%s)", st, detail)
	}
	var res struct {
		ContinueURL string `json:"continue_url"`
		Page        struct {
			Type    string `json:"type"`
			Payload struct {
				Workspaces []struct {
					ID   string `json:"id"`
					Kind string `json:"kind"`
				} `json:"workspaces"`
			} `json:"payload"`
		} `json:"page"`
	}
	if json.Unmarshal(rb, &res) != nil || strings.TrimSpace(res.ContinueURL) == "" {
		return "", fmt.Errorf("chatgpt 2FA missing continue_url")
	}

	// If OpenAI shows a workspace chooser after MFA, delegate to chooseWorkspace.
	// If workspace selection fails, fall through — follow continue_url directly
	// and let OpenAI auto-select the default workspace via redirect.
	if res.Page.Type == "workspace" {
		payloadRaw := make(map[string]any)
		json.Unmarshal(rb, &struct{ Page *struct{ Payload *map[string]any `json:"payload"` } `json:"page"` }{&struct{ Payload *map[string]any `json:"payload"` }{&payloadRaw}})
		wsURL, wsErr := chooseWorkspace(res.ContinueURL, payloadRaw, "", doJSON, getSentinel)
		if wsErr != nil {
			log.Printf("[chatgpt] workspace selection failed, following continue_url directly: %v", wsErr)
		}
		if wsErr == nil && wsURL != "" {
			return wsURL, nil
		}
	}

	return res.ContinueURL, nil
}

// chooseWorkspace picks a workspace from the OpenAI workspace chooser page.
// If the continue_url already points to an OAuth callback, skip workspace
// selection entirely. Otherwise POST org_id to authorize/continue.
func chooseWorkspace(wsPageURL string, payload map[string]any, preferKind string, doJSON jsonCaller, getSentinel sentinelFn) (string, error) {
	// If continue_url already carries an OAuth callback, skip selection.
	if strings.Contains(wsPageURL, "oauth2/auth") || strings.Contains(wsPageURL, "login_verifier=") || strings.Contains(wsPageURL, "/auth/callback") {
		log.Printf("[chatgpt] workspace continue_url is already an OAuth callback, skipping selection")
		return wsPageURL, nil
	}

	type ws struct {
		ID   string
		Kind string
	}
	var workspaces []ws
	if factors, ok := payload["workspaces"].([]any); ok {
		for _, f := range factors {
			fm, ok := f.(map[string]any)
			if !ok {
				continue
			}
			id, _ := fm["id"].(string)
			kind, _ := fm["kind"].(string)
			if id != "" {
				workspaces = append(workspaces, ws{ID: id, Kind: kind})
			}
		}
	}
	if len(workspaces) == 0 {
		return "", nil // no workspaces, caller uses continueURL as-is
	}
	// Pick preferred kind if named; else prefer the FIRST NON-personal workspace
	// (business/team/workspace — these are usually the paid plan the user wants).
	// Fall back to the first workspace (likely personal) only if all are personal.
	pick := workspaces[0]
	if preferKind != "" {
		for _, w := range workspaces {
			if w.Kind == preferKind {
				pick = w
				break
			}
		}
	} else {
		for _, w := range workspaces {
			if w.Kind != "personal" && w.Kind != "" {
				pick = w
				break
			}
		}
	}
	// Log all options for debugging which one gets picked.
	var kinds []string
	for _, w := range workspaces {
		kinds = append(kinds, w.Kind)
	}
	log.Printf("[chatgpt] workspace picking id=%s kind=%s from %d options [%s]", pick.ID, pick.Kind, len(workspaces), strings.Join(kinds, ","))

	// Visit the workspace page first (OpenAI requires the GET before the POST).
	doJSON(http.MethodGet, wsPageURL, nil, "", "", "https://auth.openai.com/", "")

	// POST workspace selection to the dedicated workspace/select endpoint.
	// OpenAI moved this off /authorize/continue (which only accepts username/email now).
	wsBody, _ := json.Marshal(map[string]string{"workspace_id": pick.ID})
	wsSentinel := ""
	if getSentinel != nil {
		wsSentinel, _ = getSentinel("authorize_continue")
	}
	wsSt, wsRb, wsErr := doJSON(http.MethodPost, authWorkspaceURL, wsBody, "application/json", "https://auth.openai.com", wsPageURL, wsSentinel)
	if wsErr != nil || wsSt != http.StatusOK {
		detail := ""
		if len(wsRb) > 0 && len(wsRb) < 500 {
			detail = " body=" + string(wsRb)
		}
		log.Printf("[chatgpt] workspace select id=%s kind=%s status=%d%s", pick.ID, pick.Kind, wsSt, detail)
		return "", fmt.Errorf("chatgpt workspace select failed (status=%d)", wsSt)
	}
	var wsRes struct {
		ContinueURL string `json:"continue_url"`
	}
	if json.Unmarshal(wsRb, &wsRes) != nil || strings.TrimSpace(wsRes.ContinueURL) == "" {
		return "", fmt.Errorf("chatgpt workspace missing continue_url")
	}
	return wsRes.ContinueURL, nil
}
