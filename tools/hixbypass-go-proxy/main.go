package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// HIX Bypass proxy: panel access, device lock and the mapped account's cookie.

type Config struct {
	Port                   string `json:"port"`
	TargetURL              string `json:"target_url"`
	CDNURL                 string `json:"cdn_url"`
	PublicHost             string `json:"public_host"`
	PublicScheme           string `json:"public_scheme"`
	CookieFile             string `json:"cookie_file"`
	ToolName               string `json:"tool_name"`
	UserAgent              string `json:"user_agent"`
	PanelDB                string `json:"panel_db"`
	MySQLPassword          string `json:"mysql_password"`
	BypassAuth             bool   `json:"bypass_auth"`
	HomePath               string `json:"home_path"`
	SessionDurationMinutes int    `json:"session_duration_minutes"`
}

const maxBody = 32 << 20

var (
	cfgMu sync.RWMutex
	cfg   Config
)

func getConfig() Config {
	cfgMu.RLock()
	defer cfgMu.RUnlock()
	return cfg
}

func reloadConfig(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	next := Config{
		Port: "6612", TargetURL: "https://hixbypass.com", CDNURL: "https://cdn.hixbypass.com", PublicScheme: "http",
		CookieFile: "cookie.txt", ToolName: "HIX Bypass", HomePath: "/", SessionDurationMinutes: 120,
		UserAgent: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/148.0.0.0 Safari/537.36",
	}
	if err := json.Unmarshal(b, &next); err != nil {
		return err
	}
	if next.PublicHost == "" {
		next.PublicHost = "127.0.0.1:" + next.Port
	}
	cfgMu.Lock()
	cfg = next
	cfgMu.Unlock()
	return nil
}

func main() {
	path := os.Getenv("HIXBYPASS_CONFIG")
	if path == "" {
		path = "config.json"
	}
	if err := reloadConfig(path); err != nil {
		log.Fatalf("config: %v", err)
	}
	go func() {
		for {
			time.Sleep(2 * time.Second)
			_ = reloadConfig(path)
		}
	}()
	c := getConfig()
	log.Printf("HIX Bypass proxy → %s on :%s", c.TargetURL, c.Port)
	if usesPanelAccountMode(c) && !c.BypassAuth {
		if _, err := openPanelDB(c); err != nil {
			log.Printf("WARNING: panel DB open failed: %v", err)
		}
	}
	startCDNCacheSweep()
	log.Fatal(http.ListenAndServe(":"+c.Port, http.HandlerFunc(route)))
}

func route(w http.ResponseWriter, r *http.Request) {
	switch r.URL.Path {
	case "/access":
		if c := getConfig(); usesPanelAccountMode(c) {
			servePanelAccess(w, r, c)
		} else {
			renderAccessDeniedPage(w, c)
		}
	case "/api/device-bind":
		deviceBindHandler(w, r)
	case "/api/user-limits":
		userLimitsAPIHandler(w, r)
	case "/tm-device-sw.js":
		serveDeviceSW(w, r)
	case "/__tm_access_denied":
		serveAccessDeniedHTML(w, r)
	default:
		proxyHandler(w, r)
	}
}

func proxyHandler(w http.ResponseWriter, r *http.Request) {
	c := getConfig()
	path := r.URL.Path
	panelMode := usesPanelAccountMode(c) && !c.BypassAuth
	user, website := "", 0
	if panelMode {
		name, err := panelSessionUsername(r)
		if err != nil {
			log.Printf("[AUTH] denied path=%s err=%v", path, err)
			if wantsLightDenied(r, path) {
				renderAccessDeniedPage(w, c)
			} else {
				writeJSON(w, http.StatusUnauthorized, `{"error":"access_denied","message":"Open this tool again from your access link."}`)
			}
			return
		}
		user, website = name, panelSessionWebsite(r)
		if rejectPanelDevice(w, r, c) {
			return
		}
	}
	base := requestPublicBase(r, c)

	// Site files are public: no account needed, and one stored copy serves everyone.
	if strings.HasPrefix(path, hixCDNPrefix) {
		serveCDN(w, r, c, base)
		return
	}
	if pageBlocked(path) {
		log.Printf("[BLOCK] user=%s path=%s", user, path)
		recordBlockedPath(c, r, user)
		if strings.HasPrefix(path, "/api/") || strings.HasPrefix(path, "/_next/") {
			writeJSON(w, http.StatusNotFound, `{"error":"not_available"}`)
		} else {
			http.Redirect(w, r, c.HomePath, http.StatusFound)
		}
		return
	}

	var acc ToolAccount
	if panelMode {
		var err error
		if acc, err = loadPanelSessionAccount(c, ctSessionToken(r)); err != nil {
			log.Printf("[ACCOUNT] user=%s: %v", user, err)
			renderNoActiveAccountsPage(w, c)
			return
		}
	} else if b, err := os.ReadFile(c.CookieFile); err == nil {
		acc.Cookie = string(b)
	}
	if ua := strings.TrimSpace(acc.UserAgent); ua != "" {
		c.UserAgent = ua
	}
	cookie := accountCookieHeader(acc.Cookie)

	// A page opened with a dead login would only offer to sign in, so check before showing it.
	if panelMode && isDocumentNavigation(r) && loginState(c, acc, cookie) == loginDead {
		if tryHixAccountSwap(w, r, c, user, acc.ID, acc.Name, "session_expired") {
			return
		}
	}

	procs, isTRPC := trpcProcedures(path)
	var body []byte
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		if err != nil || len(b) > maxBody {
			writeJSON(w, http.StatusRequestEntityTooLarge, `{"error":"too_large"}`)
			return
		}
		body = b
	}
	words := 0
	if isTRPC && r.Method == http.MethodPost {
		if bad := blockedMutation(procs); bad != "" {
			log.Printf("[BLOCK] user=%s call=%s", user, bad)
			writeJSON(w, http.StatusForbidden, trpcError(procs, r, "This option is not available here."))
			return
		}
		words = billableWords(procs, r, body)
		if panelMode && words > 0 && !panelMeterAllow(user, website, hixWordsKey, words) {
			log.Printf("[CREDIT] blocked user=%s words=%d", user, words)
			w.Header().Set("X-TM-Limit", hixWordsKey)
			writeJSON(w, http.StatusForbidden, trpcError(procs, r, "You have used the daily Words limit for "+toolDisplayName(c)+". The limit resets at midnight (12:00 AM IST)."))
			return
		}
	}

	resp, err := fetchUpstream(r, c, c.TargetURL+r.URL.RequestURI(), body, cookie, acc.Proxy)
	if err != nil {
		log.Printf("[UPSTREAM] %s %s: %v", r.Method, path, err)
		if isProxyDialError(err) {
			recordProxyFailure(c, r, user, err.Error())
			renderProxyProblem(w, r)
			return
		}
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	out, err := readBody(resp)
	if err != nil {
		http.Error(w, "read error", http.StatusBadGateway)
		return
	}

	ct := resp.Header.Get("Content-Type")
	if panelMode && resp.StatusCode == http.StatusUnauthorized {
		forgetLoginState(acc.ID)
	}
	switch {
	case isTRPC && strings.Contains(ct, "json"):
		if words > 0 {
			n := chargedWords(procs, r, body, out)
			if panelMode && n > 0 {
				panelMeterCharge(user, website, hixWordsKey, hixWordsLabel, path, n)
			}
			if n < words {
				log.Printf("[HIX] user=%s call=%s status=%d not charged in full: %s", user, strings.Join(procs, ","), resp.StatusCode, trpcOutcome(out))
			}
		}
		out = hideAccount(hideOwnerNames(procs, r, hideSharedHistory(procs, r, out)))
	case path == "/api/auth/session":
		out = hideAccount(hideOwnerName(out))
	case strings.Contains(ct, "text/html"):
		out = rewriteHosts(out, c, base)
		if panelMode {
			out = injectHead(out, limitWidgetScript(toolDisplayName(c))+hixPageStyle)
			out = injectDeviceHTML(out)
		} else {
			out = injectHead(out, hixPageStyle)
		}
	case strings.HasPrefix(path, "/_next/"), strings.HasPrefix(path, "/api/i18n"):
		out = rewriteHosts(out, c, base)
	}

	copyHeaders(w, resp.Header, c, base)
	if strings.Contains(ct, "text/html") {
		w.Header().Set("Content-Security-Policy", hixScriptPolicy)
	}
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "json") {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = w.Write(out)
	}
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// fetchUpstream sends the browser's request on, with the account's cookie in place of the browser's own.
func fetchUpstream(r *http.Request, c Config, target string, body []byte, cookie, proxy string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(r.Context(), r.Method, target, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	for k, vv := range r.Header {
		lk := strings.ToLower(k)
		if strings.HasPrefix(lk, "x-forwarded") || strings.HasPrefix(lk, "cf-") || strings.HasPrefix(lk, "x-device-") {
			continue
		}
		switch lk {
		case "host", "connection", "content-length", "cookie", "x-real-ip", "x-original-host", "true-client-ip", "accept-encoding",
			"origin", "referer", "user-agent", "if-none-match", "if-modified-since", "transfer-encoding", "upgrade":
			continue
		}
		req.Header[k] = vv
	}
	req.Header.Set("Accept-Encoding", "gzip")
	req.Header.Set("User-Agent", c.UserAgent)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	if r.Header.Get("Origin") != "" {
		req.Header.Set("Origin", c.TargetURL)
	}
	if ref, err := url.Parse(r.Header.Get("Referer")); err == nil && ref.Path != "" {
		req.Header.Set("Referer", c.TargetURL+ref.RequestURI())
	}
	return upstreamHTTPClient(proxy).Do(req)
}

func readBody(resp *http.Response) ([]byte, error) {
	b, err := io.ReadAll(resp.Body)
	if err != nil || resp.Header.Get("Content-Encoding") != "gzip" || len(b) == 0 {
		return b, err
	}
	zr, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// copyHeaders leaves out Set-Cookie: the account's renewed login must never reach the customer's browser.
func copyHeaders(w http.ResponseWriter, h http.Header, c Config, base string) {
	for k, vv := range h {
		switch strings.ToLower(k) {
		case "set-cookie", "content-length", "content-encoding", "transfer-encoding", "connection", "strict-transport-security",
			"content-security-policy", "content-security-policy-report-only", "x-frame-options", "report-to", "nel", "alt-svc":
			continue
		}
		for _, v := range vv {
			if strings.EqualFold(k, "Location") {
				v = string(rewriteHosts([]byte(v), c, base))
			}
			w.Header().Add(k, v)
		}
	}
}

func rewriteHosts(body []byte, c Config, base string) []byte {
	body = bytes.ReplaceAll(body, []byte(c.CDNURL), []byte(base+strings.TrimSuffix(hixCDNPrefix, "/")))
	return bytes.ReplaceAll(body, []byte(c.TargetURL), []byte(base))
}

func injectHead(body []byte, html string) []byte {
	i := bytes.Index(body, []byte("<head"))
	if i < 0 {
		return body
	}
	j := bytes.IndexByte(body[i:], '>')
	if j < 0 {
		return body
	}
	at := i + j + 1
	return append(append(append(make([]byte, 0, len(body)+len(html)), body[:at]...), html...), body[at:]...)
}
