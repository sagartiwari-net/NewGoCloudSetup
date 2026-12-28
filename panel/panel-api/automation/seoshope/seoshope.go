package seoshope

// Recipe keeps the Seoshope aMember portal session (PHPSESSID + amember_nr),
// then opens locked.seoshope.com/semrush/?acct=N and captures the per-account
// sr_gate cookie for semnew.accesstool.in. Login may require Cloudflare Turnstile;
// paste a fresh portal cookie into Storage when HTTP login is blocked.

import (
	"context"
	"encoding/json"
	"errors"
	"html"
	"io"
	"log"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"panel-api/automation"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	baseURL         = "https://app.seoshope.com"
	loginURL        = "https://app.seoshope.com/login"
	memberURL       = "https://app.seoshope.com/member"
	semPageURL      = "https://app.seoshope.com/page/sem"
	lockedLaunch    = "https://locked.seoshope.com/semrush/?acct="
	lockedAuditLaunch = "https://locked.seoshope.com/semaudit?acct="
	statusURL       = "https://semnew.accesstool.in/sem_proxy.php"
	toolHost        = "semnew.accesstool.in"
	portalHost      = "seoshope.com"
	userAgent       = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	httpWait        = 35 * time.Second
	safeWebLimit    = 4900
	maxSemAccounts  = 6
	maxAuditAccounts = 5 // portal buttons: SEMrush Audit Server 1–5
)

var (
	attemptRE   = regexp.MustCompile(`(?i)name=["']login_attempt_id["'][^>]*value=["']([^"']+)["']|value=["']([^"']+)["'][^>]*name=["']login_attempt_id["']`)
	gateHrefRE  = regexp.MustCompile(`(?i)window\.location\.href\s*=\s*"([^"]+)"`)
	titleRE     = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	gateMetaRE  = regexp.MustCompile(`(?i)content=["']\d+\s*;\s*url=([^"']+)["']`)
)

type Recipe struct{}

func (Recipe) PortalHost() string { return portalHost }

func (Recipe) Check(ctx context.Context, cookies []automation.Cookie) (bool, []automation.Cookie, error) {
	if len(filterPortal(cookies)) == 0 {
		return false, nil, nil
	}
	client, jar, record, err := newClient(12)
	if err != nil {
		return false, nil, automation.ErrTimeout
	}
	seedPortal(jar, cookies)
	body, landed, err := get(ctx, client, memberURL, baseURL+"/")
	if err != nil {
		return false, nil, err
	}
	if showsLogin(body, landed) || !showsMember(body, landed) {
		return false, nil, nil
	}
	updated := automation.MergeCookieSets(storedCookies(cookies), exportPortal(jar, record))
	if len(updated) == 0 {
		updated = storedCookies(cookies)
	}
	return true, updated, nil
}

func (Recipe) Login(ctx context.Context, username, password string) ([]automation.Cookie, error) {
	if strings.TrimSpace(username) == "" || strings.TrimSpace(password) == "" {
		return nil, automation.ErrLoginPage
	}
	client, jar, record, err := newClient(12)
	if err != nil {
		return nil, automation.ErrTimeout
	}
	htmlBody, _, err := get(ctx, client, loginURL, baseURL+"/")
	if err != nil {
		return nil, err
	}
	form := url.Values{}
	form.Set("amember_login", username)
	form.Set("amember_pass", password)
	form.Set("amember_redirect_url", "/member")
	if match := attemptRE.FindStringSubmatch(htmlBody); len(match) > 0 {
		attemptID := match[1]
		if attemptID == "" && len(match) > 2 {
			attemptID = match[2]
		}
		if attemptID != "" {
			form.Set("login_attempt_id", attemptID)
		}
	}
	body, landed, err := post(ctx, client, loginURL, form)
	if err != nil {
		return nil, err
	}
	if turnstileBlocked(body) {
		log.Printf("[automation] seoshope login blocked by turnstile/captcha page=%s", automation.Where(landed))
		return nil, automation.At(automation.ErrRejected, landed)
	}
	member, memberLanded, err := get(ctx, client, memberURL, loginURL)
	if err != nil {
		return nil, err
	}
	if showsLogin(member, memberLanded) || !showsMember(member, memberLanded) {
		if turnstileBlocked(body) || turnstileBlocked(member) {
			return nil, automation.At(automation.ErrRejected, memberLanded)
		}
		return nil, automation.At(automation.ErrLoginPage, memberLanded)
	}
	cookies := exportPortal(jar, record)
	log.Printf("[automation] seoshope login page=%s cookies=%s", automation.Where(memberLanded), automation.Names(cookies))
	if len(cookies) == 0 {
		return nil, automation.At(automation.ErrLoginPage, memberLanded)
	}
	return cookies, nil
}

// Capture opens one Semrush access slot. Upstream may include ?acct=N (default 1).
func (Recipe) Capture(ctx context.Context, portal []automation.Cookie, upstreamURL string) ([]automation.Cookie, error) {
	acct := 1
	if parsed, err := url.Parse(strings.TrimSpace(upstreamURL)); err == nil {
		if v := strings.TrimSpace(parsed.Query().Get("acct")); v != "" {
			if n, err := strconv.Atoi(v); err == nil && n >= 1 && n <= maxSemAccounts {
				acct = n
			}
		}
	}
	return CaptureAcct(ctx, portal, acct)
}

// AvailableAccts returns working Semrush access accounts (1..6) under the safe web limit.
func AvailableAccts(ctx context.Context) ([]int, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, statusURL+"?t="+strconv.FormatInt(time.Now().Unix(), 10), nil)
	if err != nil {
		return nil, automation.ErrTimeout
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, automation.ErrTimeout
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, automation.ErrTimeout
	}
	var payload struct {
		OK   bool `json:"ok"`
		Bots map[string]struct {
			OK       bool `json:"ok"`
			Accounts []struct {
				Acct    int  `json:"acct"`
				Working bool `json:"working"`
				Web     int  `json:"web"`
			} `json:"accounts"`
		} `json:"bots"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || !payload.OK {
		// Fallback: try all 1..6 when status API is down (matches portal JS behavior).
		out := make([]int, 0, maxSemAccounts)
		for i := 1; i <= maxSemAccounts; i++ {
			out = append(out, i)
		}
		return out, nil
	}
	seen := map[int]bool{}
	var out []int
	for _, bot := range payload.Bots {
		if !bot.OK {
			continue
		}
		for _, a := range bot.Accounts {
			if a.Acct < 1 || a.Acct > maxSemAccounts || seen[a.Acct] {
				continue
			}
			if a.Working && a.Web < safeWebLimit {
				seen[a.Acct] = true
				out = append(out, a.Acct)
			}
		}
	}
	if len(out) == 0 {
		return nil, automation.ErrDenied
	}
	// stable order
	for i := 0; i < len(out); i++ {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out, nil
}

// CaptureAcct launches locked.seoshope.com/semrush/?acct=N and returns sr_gate for the tool host.
func CaptureAcct(ctx context.Context, portal []automation.Cookie, acct int) ([]automation.Cookie, error) {
	return captureLockedAcct(ctx, portal, acct, maxSemAccounts, lockedLaunch, "semrush")
}

// CaptureAuditAcct launches locked.seoshope.com/semaudit?acct=N (Site Audit servers 1–5)
// and returns a per-account sr_gate. One cookie is NOT shared across audit accts —
// same pattern as Semrush toolkit (sr_gate embeds the acct id).
func CaptureAuditAcct(ctx context.Context, portal []automation.Cookie, acct int) ([]automation.Cookie, error) {
	return captureLockedAcct(ctx, portal, acct, maxAuditAccounts, lockedAuditLaunch, "siteaudit")
}

func captureLockedAcct(ctx context.Context, portal []automation.Cookie, acct, maxAcct int, launchPrefix, kind string) ([]automation.Cookie, error) {
	if acct < 1 || acct > maxAcct {
		return nil, automation.ErrUpstream
	}
	if len(filterPortal(portal)) == 0 {
		return nil, automation.ErrLoginPage
	}
	client, jar, record, err := newClient(18)
	if err != nil {
		return nil, automation.ErrTimeout
	}
	seedPortal(jar, portal)

	memberHTML, memberLanded, err := get(ctx, client, memberURL, baseURL+"/")
	if err != nil {
		return nil, err
	}
	if showsLogin(memberHTML, memberLanded) {
		return nil, automation.At(automation.ErrLoginPage, memberLanded)
	}

	launch := launchPrefix + strconv.Itoa(acct)
	body, landed, err := get(ctx, client, launch, semPageURL)
	if err != nil {
		return nil, err
	}
	if showsLogin(body, landed) {
		return nil, automation.At(automation.ErrLoginPage, landed)
	}
	gate := extractGateURL(body)
	if gate == "" {
		return nil, automation.At(automation.ErrNoCookie, landed)
	}
	toolHTML, toolLanded, answer, err := getAnswer(ctx, client, gate, launch)
	if err != nil {
		return nil, err
	}
	if guestTool(toolHTML, toolLanded) {
		return nil, automation.AtAnswer(automation.ErrLoginPage, toolLanded, answer)
	}
	cookies := exportTool(jar, record)
	log.Printf("[automation] seoshope capture kind=%s acct=%d page=%s answer=%q cookies=%s", kind, acct, automation.Where(toolLanded), answer, automation.Names(cookies))
	if len(cookies) == 0 {
		return nil, automation.AtAnswer(automation.ErrNoCookie, toolLanded, answer)
	}
	return cookies, nil
}

func extractGateURL(body string) string {
	if match := gateHrefRE.FindStringSubmatch(body); len(match) > 1 {
		return html.UnescapeString(strings.ReplaceAll(match[1], `\/`, `/`))
	}
	if match := gateMetaRE.FindStringSubmatch(body); len(match) > 1 {
		return html.UnescapeString(strings.ReplaceAll(match[1], `\/`, `/`))
	}
	return ""
}

func newClient(maxRedirects int) (*http.Client, *cookiejar.Jar, *cookieRecord, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, nil, nil, err
	}
	record := &cookieRecord{}
	client := &http.Client{
		Timeout: httpWait,
		Jar:     jar,
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			resp, err := http.DefaultTransport.RoundTrip(req)
			if err != nil {
				return resp, err
			}
			if resp != nil {
				record.note(resp.Cookies())
			}
			return resp, err
		}),
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return automation.At(automation.ErrLoginPage, requestURL(req))
			}
			return nil
		},
	}
	return client, jar, record, nil
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (fn roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return fn(req)
}

type cookieRecord struct {
	mu    sync.Mutex
	saved map[string]http.Cookie
}

func (r *cookieRecord) note(cookies []*http.Cookie) {
	if r == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.saved == nil {
		r.saved = map[string]http.Cookie{}
	}
	for _, cookie := range cookies {
		if cookie == nil || cookie.Name == "" {
			continue
		}
		copy := *cookie
		if copy.Expires.IsZero() && copy.MaxAge > 0 {
			copy.Expires = time.Now().Add(time.Duration(copy.MaxAge) * time.Second)
		}
		r.saved[cookie.Name+"|"+cookie.Value] = copy
	}
}

func (r *cookieRecord) get(name, value string) (http.Cookie, bool) {
	if r == nil {
		return http.Cookie{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	cookie, ok := r.saved[name+"|"+value]
	return cookie, ok
}

func get(ctx context.Context, client *http.Client, rawURL, referer string) (string, string, error) {
	body, landed, _, err := getAnswer(ctx, client, rawURL, referer)
	return body, landed, err
}

// getAnswer also says what the page answered: the status, whether Cloudflare stopped the request, and the title.
func getAnswer(ctx context.Context, client *http.Client, rawURL, referer string) (string, string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return "", "", "", automation.ErrTimeout
	}
	setHeaders(req)
	if referer != "" {
		req.Header.Set("Referer", referer)
	}
	return readAnswer(client, req, rawURL)
}

func post(ctx context.Context, client *http.Client, rawURL string, form url.Values) (string, string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, strings.NewReader(form.Encode()))
	if err != nil {
		return "", "", automation.ErrTimeout
	}
	setHeaders(req)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", baseURL)
	req.Header.Set("Referer", loginURL)
	return read(client, req, rawURL)
}

func read(client *http.Client, req *http.Request, rawURL string) (string, string, error) {
	body, landed, _, err := readAnswer(client, req, rawURL)
	return body, landed, err
}

func readAnswer(client *http.Client, req *http.Request, rawURL string) (string, string, string, error) {
	log.Printf("[automation] seoshope %s %s", req.Method, automation.Where(rawURL))
	resp, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return "", "", "", automation.ErrTimeout
		}
		var page *automation.PageError
		if errors.As(err, &page) {
			return "", "", "", err
		}
		return "", "", "", automation.ErrTimeout
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
	if err != nil {
		return "", "", "", automation.ErrTimeout
	}
	landed := rawURL
	if resp.Request != nil && resp.Request.URL != nil {
		landed = resp.Request.URL.String()
	}
	return string(body), landed, describeAnswer(resp, string(body)), nil
}

func describeAnswer(resp *http.Response, body string) string {
	answer := "HTTP " + strconv.Itoa(resp.StatusCode)
	if how := resp.Header.Get("Cf-Mitigated"); how != "" {
		answer += ", Cloudflare " + how
	}
	if match := titleRE.FindStringSubmatch(body); len(match) > 1 {
		title := []rune(strings.Join(strings.Fields(html.UnescapeString(match[1])), " "))
		if len(title) > 60 {
			title = title[:60]
		}
		if len(title) > 0 {
			answer += ", " + string(title)
		}
	}
	return answer
}

func setHeaders(req *http.Request) {
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("Accept-Language", "en-US,en;q=0.9")
}

func requestURL(req *http.Request) string {
	if req == nil || req.URL == nil {
		return ""
	}
	return req.URL.String()
}

func seedPortal(jar *cookiejar.Jar, cookies []automation.Cookie) {
	widened := make([]automation.Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		if strings.TrimSpace(cookie.Name) == "" || cookie.Value == "" {
			continue
		}
		widened = append(widened, portalDefaults(cookie))
	}
	automation.SeedCookieJar(jar, widened, portalHost)
	automation.SeedCookieJar(jar, widened, "app.seoshope.com")
	automation.SeedCookieJar(jar, widened, "locked.seoshope.com")
	automation.SeedCookieJar(jar, widened, "www.seoshope.com")
}

func exportPortal(jar *cookiejar.Jar, record *cookieRecord) []automation.Cookie {
	var out []automation.Cookie
	for _, cookie := range automation.JarCookies(jar, []string{baseURL + "/", loginURL, memberURL}) {
		name := strings.ToLower(cookie.Name)
		if name != "phpsessid" && name != "amember_nr" {
			continue
		}
		if saved, ok := record.get(cookie.Name, cookie.Value); ok {
			applySaved(&cookie, saved)
		}
		out = append(out, portalDefaults(cookie))
	}
	return filterPortal(out)
}

func exportTool(jar *cookiejar.Jar, record *cookieRecord) []automation.Cookie {
	hosts := []string{
		"https://" + toolHost + "/",
		"https://" + toolHost + "/analytics/overview/",
		"https://" + toolHost + "/projects/",
	}
	var out []automation.Cookie
	seen := map[string]bool{}
	for _, cookie := range automation.JarCookies(jar, hosts) {
		if strings.EqualFold(cookie.Name, "sr_gate") || usefulToolCookie(cookie) {
			if saved, ok := record.get(cookie.Name, cookie.Value); ok {
				applySaved(&cookie, saved)
			}
			cookie = toolDefaults(cookie)
			key := strings.ToLower(cookie.Name) + "|" + cookie.Value
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, cookie)
		}
	}
	// Prefer record-saved sr_gate even if jar domain quirks drop it.
	if record != nil {
		record.mu.Lock()
		for _, saved := range record.saved {
			if !strings.EqualFold(saved.Name, "sr_gate") || saved.Value == "" {
				continue
			}
			c := automation.Cookie{
				Name:     saved.Name,
				Value:    saved.Value,
				Domain:   saved.Domain,
				Path:     saved.Path,
				HTTPOnly: saved.HttpOnly,
				Secure:   saved.Secure,
			}
			if !saved.Expires.IsZero() {
				v := float64(saved.Expires.Unix())
				c.ExpirationDate = &v
				c.Session = false
			}
			c = toolDefaults(c)
			key := strings.ToLower(c.Name) + "|" + c.Value
			if !seen[key] {
				seen[key] = true
				out = append(out, c)
			}
		}
		record.mu.Unlock()
	}
	return out
}

func usefulToolCookie(cookie automation.Cookie) bool {
	name := strings.ToLower(cookie.Name)
	switch name {
	case "sr_gate", "proxy_token", "ct_session", "snav_last_sidebar_tk":
		return true
	default:
		return false
	}
}

func applySaved(cookie *automation.Cookie, saved http.Cookie) {
	if strings.TrimSpace(saved.Domain) != "" {
		cookie.Domain = saved.Domain
	}
	if saved.Path != "" {
		cookie.Path = saved.Path
	}
	cookie.HTTPOnly = saved.HttpOnly
	cookie.Secure = saved.Secure
	if !saved.Expires.IsZero() {
		v := float64(saved.Expires.Unix())
		cookie.ExpirationDate = &v
		cookie.Session = false
	}
}

func storedCookies(cookies []automation.Cookie) []automation.Cookie {
	out := make([]automation.Cookie, 0, len(cookies))
	for _, cookie := range cookies {
		out = append(out, portalDefaults(cookie))
	}
	return filterPortal(out)
}

func portalDefaults(cookie automation.Cookie) automation.Cookie {
	switch strings.ToLower(cookie.Name) {
	case "phpsessid", "amember_nr":
	default:
		return cookie
	}
	cookie.Domain = "." + portalHost
	cookie.HostOnly = false
	cookie.Secure = true
	cookie.HTTPOnly = true
	if cookie.Path == "" {
		cookie.Path = "/"
	}
	if cookie.SameSite == nil {
		label := "lax"
		cookie.SameSite = &label
	}
	return cookie
}

func toolDefaults(cookie automation.Cookie) automation.Cookie {
	if strings.EqualFold(cookie.Name, "sr_gate") {
		cookie.Domain = toolHost
		cookie.HostOnly = true
		cookie.Secure = true
		cookie.HTTPOnly = true
		if cookie.Path == "" {
			cookie.Path = "/"
		}
	}
	return cookie
}

func filterPortal(cookies []automation.Cookie) []automation.Cookie {
	var out []automation.Cookie
	for _, cookie := range cookies {
		if cookie.Name == "" || cookie.Value == "" {
			continue
		}
		name := strings.ToLower(cookie.Name)
		if name != "phpsessid" && name != "amember_nr" {
			continue
		}
		out = append(out, cookie)
	}
	return out
}

func showsLogin(body, landed string) bool {
	low := strings.ToLower(body)
	land := strings.ToLower(landed)
	if strings.Contains(land, "/login") && strings.Contains(low, "amember_login") {
		return true
	}
	return strings.Contains(low, "amember_login") && strings.Contains(low, "amember_pass") &&
		(strings.Contains(low, "please login") || strings.Contains(low, "login to your account"))
}

func showsMember(body, landed string) bool {
	low := strings.ToLower(body)
	land := strings.ToLower(landed)
	if strings.Contains(land, "/member") && (strings.Contains(low, "membership") || strings.Contains(low, "logout") || strings.Contains(low, "log out")) {
		return true
	}
	return strings.Contains(low, "your membership") || (strings.Contains(low, "logout") && !showsLogin(body, landed))
}

func turnstileBlocked(body string) bool {
	low := strings.ToLower(body)
	return strings.Contains(low, "cf-turnstile") || strings.Contains(low, "turnstile") ||
		strings.Contains(low, "anti spam check failed") || strings.Contains(low, "recaptcha")
}

func guestTool(body, landed string) bool {
	low := strings.ToLower(body)
	if strings.Contains(low, `"user_type":"unlogged"`) || strings.Contains(low, `"user_type", "unlogged"`) {
		return true
	}
	if strings.Contains(low, "don't have a semrush account") || strings.Contains(low, "don&#39;t have a semrush account") {
		return true
	}
	land := strings.ToLower(landed)
	if strings.Contains(land, "seoshope.com/login") || strings.Contains(land, "ban.php") {
		return true
	}
	return false
}

// PoolGroupForAcct is stored on recloud_pool_slots.pool_group for stable acct mapping.
func PoolGroupForAcct(acct int) string {
	return "seoshope_acct_" + strconv.Itoa(acct)
}

// AcctFromPoolGroup parses seoshope_acct_N from pool_group.
func AcctFromPoolGroup(group string) int {
	group = strings.TrimSpace(strings.ToLower(group))
	if !strings.HasPrefix(group, "seoshope_acct_") {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(group, "seoshope_acct_"))
	if n < 1 || n > maxSemAccounts {
		return 0
	}
	return n
}

// AuditPoolGroupForAcct tags Site Audit pool slots (separate from Semrush toolkit accts).
func AuditPoolGroupForAcct(acct int) string {
	return "seoshope_audit_" + strconv.Itoa(acct)
}

// AuditAcctFromPoolGroup parses seoshope_audit_N.
func AuditAcctFromPoolGroup(group string) int {
	group = strings.TrimSpace(strings.ToLower(group))
	if !strings.HasPrefix(group, "seoshope_audit_") {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimPrefix(group, "seoshope_audit_"))
	if n < 1 || n > maxAuditAccounts {
		return 0
	}
	return n
}

// DefaultUpstream is the shared Semrush reverse-proxy host for all Seoshope accts.
func DefaultUpstream() string {
	return "https://" + toolHost
}

// DefaultAuditUpstream is the Site Audit reverse-proxy host (same accesstool gateway;
// account separation is via per-acct sr_gate from /semaudit?acct=N).
func DefaultAuditUpstream() string {
	return "https://" + toolHost
}

// MaxAuditAccounts is the number of SEMrush Audit Server buttons on the portal.
func MaxAuditAccounts() int { return maxAuditAccounts }
