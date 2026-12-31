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

// Academi (academi.cx) proxy: panel access, device lock and the mapped account's cookie.

type Config struct {
	Port                   string `json:"port"`
	TargetURL              string `json:"target_url"`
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
		Port: "6614", TargetURL: "https://academi.cx", PublicScheme: "http",
		CookieFile: "cookie.txt", ToolName: "Academi", HomePath: "/dashboard", SessionDurationMinutes: 120,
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
	path := os.Getenv("ACADEMI_CONFIG")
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
	log.Printf("Academi proxy → %s on :%s", c.TargetURL, c.Port)
	if usesPanelAccountMode(c) && !c.BypassAuth {
		if _, err := openPanelDB(c); err != nil {
			log.Printf("WARNING: panel DB open failed: %v", err)
		}
	}
	loadOwners()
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
				writeJSON(w, http.StatusUnauthorized, `{"error":"Open this tool again from your access link."}`)
			}
			return
		}
		user, website = name, panelSessionWebsite(r)
		if rejectPanelDevice(w, r, c) {
			return
		}
	}
	base := requestPublicBase(r, c)
	owner := ownerKey(website, user)

	if strings.HasPrefix(path, uploadPrefix) {
		serveUpload(w, r, c, owner)
		return
	}
	if strings.Contains(path, "//") || strings.Contains(path, "/.") || strings.Contains(path, "\\") {
		http.NotFound(w, r) // a differently spelled address must not slip past the checks below
		return
	}
	if silentPath(path) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if pathBlocked(r.Method, path) {
		log.Printf("[BLOCK] user=%s %s %s", user, r.Method, path)
		if strings.HasPrefix(path, "/api/") {
			writeJSON(w, http.StatusForbidden, `{"error":"This option is not available here."}`)
			return
		}
		recordBlockedPath(c, r, user)
		http.Redirect(w, r, base+c.HomePath, http.StatusTemporaryRedirect)
		return
	}

	var body []byte
	if r.Body != nil && r.Method != http.MethodGet && r.Method != http.MethodHead {
		b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
		if err != nil || len(b) > maxBody {
			writeJSON(w, http.StatusRequestEntityTooLarge, `{"error":"That file is too large."}`)
			return
		}
		body = b
	}
	// One login serves many customers, so papers and results open only for the person who made them.
	if id, ok := ownedByOther(owner, r, body); !ok {
		log.Printf("[PRIVATE] user=%s %s item not theirs: %s", user, r.Method, shortID(id))
		if strings.HasPrefix(path, "/api/") {
			writeJSON(w, http.StatusNotFound, `{"error":"Not found."}`)
		} else {
			http.Redirect(w, r, base+c.HomePath, http.StatusTemporaryRedirect)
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
		if tryAcademiAccountSwap(w, r, c, user, acc.ID, acc.Name, "session_expired") {
			return
		}
	}

	billed := billedCall(r.Method, path)
	if panelMode && billed && !panelMeterAllow(user, website, acadChecksKey, 1) {
		log.Printf("[CREDIT] blocked user=%s", user)
		w.Header().Set("X-TM-Limit", acadChecksKey)
		writeJSON(w, http.StatusForbidden, `{"error":"You have used the daily Checks limit. The limit resets at midnight (12:00 AM IST)."}`)
		return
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
	defer func() { resp.Body.Close() }()
	if stored, ok := followToStorage(r, c, resp); ok {
		resp.Body.Close()
		resp = stored
	}
	out, err := readBody(resp)
	if err != nil {
		http.Error(w, "read error", http.StatusBadGateway)
		return
	}
	ct := resp.Header.Get("Content-Type")
	if strings.HasPrefix(path, "/api/") {
		log.Printf("[API] user=%s %s %s %d", user, r.Method, logPath(path), resp.StatusCode)
	}
	if loc := resp.Header.Get("Location"); resp.StatusCode == http.StatusUnauthorized || strings.HasSuffix(loc, "/login") {
		forgetLoginState(acc.ID)
	}
	if resp.StatusCode < 300 {
		if billed && panelMode && workAccepted(path, out) {
			panelMeterCharge(user, website, acadChecksKey, acadChecksLabel, path, 1)
		}
		out = rememberCreated(owner, r, body, out)
	}
	if kind := resultsKind(path); kind != "" && resp.StatusCode == http.StatusOK {
		html := strings.Contains(ct, "text/html")
		own, ok := onlyOwnRows(out, html, owner, kind)
		if !ok {
			log.Printf("[LIST] %s could not be filtered, showing the plain list", path)
			if html {
				serveMyResults(w, panelMode, owner)
			} else {
				http.NotFound(w, r) // the site then loads the full page
			}
			return
		}
		out = own
	}
	switch {
	case path == "/api/auth/get-session":
		out = hideSession(out, user)
	case strings.Contains(ct, "text/html"), strings.Contains(ct, "text/x-component"), strings.Contains(ct, "json"):
		out = hideOwner(out, acc.ID, user)
	case strings.Contains(ct, "javascript"):
		out = bytes.ReplaceAll(out, []byte(c.TargetURL), []byte(base))
	}
	if strings.Contains(ct, "text/html") {
		if panelMode {
			out = injectHead(out, limitWidgetScript(toolDisplayName(c))+pageExtras)
			out = injectDeviceHTML(out)
		} else {
			out = injectHead(out, pageExtras)
		}
	}

	copyHeaders(w, resp.Header, c, base)
	if strings.Contains(ct, "text/html") {
		w.Header().Set("Content-Security-Policy", scriptPolicy)
	}
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "json") || strings.Contains(ct, "text/x-component") {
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
		case "set-cookie", "link", "server-timing", "accept-ch", "critical-ch", "content-length", "content-encoding", "transfer-encoding", "connection", "strict-transport-security",
			"content-security-policy", "content-security-policy-report-only", "x-frame-options", "report-to", "nel", "alt-svc":
			continue
		}
		for _, v := range vv {
			if strings.EqualFold(k, "Location") {
				v = strings.Replace(v, c.TargetURL, base, 1)
			}
			w.Header().Add(k, v)
		}
	}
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
