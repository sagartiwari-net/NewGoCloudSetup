package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type cachedSession struct {
	websiteID   int
	username    string
	fp          string
	ip          string
	dayUsed     int
	perDayLimit int
	perMinLimit int
	showLimit   bool
	checkedAt   time.Time
}

type userRateBucket struct {
	minWindowStart time.Time
	minCount       int
	dayKey         string
	dayCount       int
	recentFamily   map[string]time.Time
}

type accessGate struct {
	panelURL string
	enabled  bool
	mu       sync.RWMutex
	cache    map[string]cachedSession
	rateMu   sync.Mutex
	rates    map[string]*userRateBucket
	client   *http.Client
}

func newAccessGate(panelURL string, enabled bool) *accessGate {
	return &accessGate{
		panelURL: strings.TrimRight(panelURL, "/"),
		enabled:  enabled,
		cache:    map[string]cachedSession{},
		rates:    map[string]*userRateBucket{},
		client:   &http.Client{Timeout: 8 * time.Second},
	}
}

func clientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		if i := strings.Index(xff, ","); i > 0 {
			return strings.TrimSpace(xff[:i])
		}
		return xff
	}
	host, _, err := net.SplitHostPort(strings.TrimSpace(r.RemoteAddr))
	if err == nil && host != "" {
		return host
	}
	return strings.TrimSpace(r.RemoteAddr)
}

func requestFingerprint(r *http.Request) string {
	// Keep fingerprint stable across document navigations, XHR/fetch, and non-HTTPS localhost requests
	// (Chrome omits Sec-Ch-Ua headers on certain subresources / workers / HTTP origins).
	raw := strings.TrimSpace(r.Header.Get("User-Agent"))
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:16])
}

func (g *accessGate) redeemWithPanel(token, ip, fp, ua string) (bool, string, string, int, string) {
	body, _ := json.Marshal(map[string]string{
		"token":       token,
		"client_ip":   ip,
		"fingerprint": fp,
		"user_agent":  ua,
	})
	resp, err := g.client.Post(g.panelURL+"/api/internal/pool/redeem", "application/json", bytes.NewReader(body))
	if err != nil {
		return false, "", "", 1800, "panel redeem error: " + err.Error()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	var res struct {
		OK           bool   `json:"ok"`
		SessionToken string `json:"session_token"`
		Username     string `json:"username"`
		MaxAge       int    `json:"max_age"`
		Reason       string `json:"reason"`
		Error        string `json:"error"`
	}
	_ = json.Unmarshal(raw, &res)
	if resp.StatusCode == 200 && res.OK && res.SessionToken != "" {
		if res.MaxAge <= 0 {
			res.MaxAge = 1800
		}
		return true, res.SessionToken, res.Username, res.MaxAge, ""
	}
	msg := res.Reason
	if msg == "" {
		msg = res.Error
	}
	if msg == "" {
		msg = "access token rejected"
	}
	return false, "", "", 1800, msg
}

func (g *accessGate) checkWithPanel(token, ip, fp, deviceProof, attemptedURL, ua string) (bool, int, string, int, int, int, bool, string) {
	body, _ := json.Marshal(map[string]string{
		"session_token": token,
		"client_ip":     ip,
		"fingerprint":   fp,
		"device_proof":  deviceProof,
		"attempted_url": attemptedURL,
		"user_agent":    ua,
	})
	resp, err := g.client.Post(g.panelURL+"/api/internal/pool/check-session", "application/json", bytes.NewReader(body))
	if err != nil {
		return false, 0, "", 0, -1, -1, true, "panel check error: " + err.Error()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16*1024))
	var res struct {
		OK          bool   `json:"ok"`
		WebsiteID   int    `json:"website_id"`
		Username    string `json:"username"`
		DayUsed     int    `json:"day_used"`
		PerDayLimit int    `json:"per_day_limit"`
		PerMinLimit int    `json:"per_min_limit"`
		ShowLimit   bool   `json:"show_limit"`
		Reason      string `json:"reason"`
		Error       string `json:"error"`
	}
	res.PerDayLimit = -1
	res.PerMinLimit = -1
	res.ShowLimit = true
	_ = json.Unmarshal(raw, &res)
	if resp.StatusCode == 200 && res.OK {
		return true, res.WebsiteID, res.Username, res.DayUsed, res.PerDayLimit, res.PerMinLimit, res.ShowLimit, ""
	}
	msg := res.Reason
	if msg == "" {
		msg = res.Error
	}
	if msg == "" {
		msg = "session rejected"
	}
	return false, 0, "", 0, -1, -1, true, msg
}

func (g *accessGate) handleAccess(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		token = strings.TrimSpace(r.URL.Query().Get("session_token"))
	}
	if token == "" {
		writeGatePage(w, http.StatusForbidden, "Access Required", "Please open this tool from the Panel Access tab.")
		return
	}
	ip := clientIP(r)
	fp := requestFingerprint(r)
	ok, sessToken, user, maxAge, reason := g.redeemWithPanel(token, ip, fp, r.UserAgent())
	if !ok {
		log.Printf("[SEC] /access rejected token=%s.. ip=%s fp=%s reason=%s", token[:min(8, len(token))], ip, fp, reason)
		writeGatePage(w, http.StatusForbidden, "Access Denied", reason)
		return
	}
	g.mu.Lock()
	g.cache[sessToken] = cachedSession{username: user, fp: fp, ip: ip, checkedAt: time.Now()}
	g.mu.Unlock()

	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     "sem_pro_session",
		Value:    sessToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
	log.Printf("[SEC] /access granted user=%s ip=%s fp=%s maxAge=%ds", user, ip, fp, maxAge)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	w.WriteHeader(http.StatusOK)
	fmt.Fprint(w, `<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"><title>Authenticating...</title>
<style>*{box-sizing:border-box;margin:0;padding:0}body{min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;background:#eef3f8;color:#0f172a;font-family:system-ui,-apple-system,Segoe UI,sans-serif}.card{width:min(440px,100%);background:#fff;border-radius:28px;box-shadow:0 24px 60px rgba(15,23,42,.08);padding:48px 36px 36px;text-align:center}.ring{width:78px;height:78px;margin:0 auto 22px;border-radius:50%;background:conic-gradient(#3b82f6 0 70deg,#e7eef8 70deg 360deg);display:grid;place-items:center;animation:spin 1s linear infinite}.lock{width:64px;height:64px;border-radius:50%;background:#fff;display:grid;place-items:center;font-size:26px;animation:spin 1s linear infinite reverse}h1{font-size:26px;font-weight:800;letter-spacing:-.03em;margin-bottom:10px}.msg{color:#64748b;font-size:15px;line-height:1.55}@keyframes spin{to{transform:rotate(360deg)}}</style></head>
<body><div class="card"><div class="ring"><div class="lock">&#128274;</div></div><h1>Authenticating...</h1><p class="msg">Verifying your device and initializing a secure session.</p></div>
<script>(function(){try{var k="tm_pro_dev_proof";var p=localStorage.getItem(k);if(!p){var a=new Uint8Array(16);crypto.getRandomValues(a);p=Array.from(a,function(b){return b.toString(16).padStart(2,"0");}).join("");localStorage.setItem(k,p);}fetch("/__pro_device_bind",{method:"POST",credentials:"same-origin",headers:{"Content-Type":"application/json","X-Device-Proof":p},body:JSON.stringify({device_proof:p})}).finally(function(){location.replace("/projects/");});}catch(e){location.replace("/projects/");}})();</script></body></html>`)
}

func (g *accessGate) handleDeviceBind(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	c, err := r.Cookie("sem_pro_session")
	if err != nil || strings.TrimSpace(c.Value) == "" {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"ok":false,"error":"no_session"}`))
		return
	}
	proof := strings.TrimSpace(r.Header.Get("X-Device-Proof"))
	if proof == "" {
		var tmp struct {
			DeviceProof string `json:"device_proof"`
		}
		_ = json.NewDecoder(r.Body).Decode(&tmp)
		proof = strings.TrimSpace(tmp.DeviceProof)
	}
	body, _ := json.Marshal(map[string]string{
		"session_token": strings.TrimSpace(c.Value),
		"device_proof":  proof,
		"client_ip":     clientIP(r),
		"user_agent":    r.UserAgent(),
	})
	resp, err := g.client.Post(g.panelURL+"/api/internal/pool/bind-device", "application/json", bytes.NewReader(body))
	if err != nil {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte(`{"ok":false}`))
		return
	}
	defer resp.Body.Close()
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(w, resp.Body)
}

func (g *accessGate) requireSession(w http.ResponseWriter, r *http.Request) bool {
	if !g.enabled {
		return true
	}
	c, err := r.Cookie("sem_pro_session")
	if err != nil || strings.TrimSpace(c.Value) == "" {
		writeGatePage(w, http.StatusForbidden, "Access Required", "Please open this tool from the Panel Access tab to start a verified session.")
		return false
	}
	token := strings.TrimSpace(c.Value)
	ip := clientIP(r)
	fp := requestFingerprint(r)
	proof := strings.TrimSpace(r.Header.Get("X-Device-Proof"))

	g.mu.RLock()
	cs, ok := g.cache[token]
	g.mu.RUnlock()
	if ok && time.Since(cs.checkedAt) < 5*time.Second && proof == "" {
		if cs.fp != fp || cs.ip != ip {
			log.Printf("[SEC] fingerprint/IP mismatch! token=%s.. expected=(%s,%s) got=(%s,%s)", token[:min(8, len(token))], cs.ip, cs.fp, ip, fp)
			_, _, _, _, _, _, _, _ = g.checkWithPanel(token, ip, fp, proof, r.URL.RequestURI(), r.UserAgent())
			g.mu.Lock()
			delete(g.cache, token)
			g.mu.Unlock()
			writeGatePage(w, http.StatusForbidden, "Session Blocked", "Device fingerprint or IP changed. Both browsers were signed out.")
			return false
		}
		return g.checkRateLimits(w, r, cs.websiteID, cs.username, cs.dayUsed, cs.perDayLimit, cs.perMinLimit)
	}

	valid, wid, user, dayUsed, perDay, perMin, showLim, reason := g.checkWithPanel(token, ip, fp, proof, r.URL.RequestURI(), r.UserAgent())
	if !valid {
		g.mu.Lock()
		delete(g.cache, token)
		g.mu.Unlock()
		log.Printf("[SEC] session invalid token=%s.. ip=%s fp=%s reason=%s", token[:min(8, len(token))], ip, fp, reason)
		writeGatePage(w, http.StatusForbidden, "Session Expired", reason)
		return false
	}
	g.mu.Lock()
	g.cache[token] = cachedSession{websiteID: wid, username: user, fp: fp, ip: ip, dayUsed: dayUsed, perDayLimit: perDay, perMinLimit: perMin, showLimit: showLim, checkedAt: time.Now()}
	g.mu.Unlock()
	return g.checkRateLimits(w, r, wid, user, dayUsed, perDay, perMin)
}

// sessionIdentity returns the panel end-user on this request (for logout analytics).
func (g *accessGate) sessionIdentity(r *http.Request) (username, ip string) {
	ip = clientIP(r)
	if g == nil || !g.enabled || r == nil {
		return "", ip
	}
	c, err := r.Cookie("sem_pro_session")
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return "", ip
	}
	token := strings.TrimSpace(c.Value)
	g.mu.RLock()
	cs, ok := g.cache[token]
	g.mu.RUnlock()
	if ok {
		return strings.TrimSpace(cs.username), ip
	}
	return "", ip
}

func (g *accessGate) getUsageSnapshot(r *http.Request) (dayUsed, dayLimit, minUsed, minLimit int, showLimit, valid bool) {
	c, err := r.Cookie("sem_pro_session")
	if err != nil || strings.TrimSpace(c.Value) == "" {
		return 0, -1, 0, -1, false, false
	}
	token := strings.TrimSpace(c.Value)
	proof := strings.TrimSpace(r.Header.Get("X-Device-Proof"))
	// Always refresh from panel so custom limit edits, show/hide, resets, single-device kick, and cookie-share detection apply immediately!
	ok, wid, user, du, dl, ml, showLim, _ := g.checkWithPanel(token, clientIP(r), requestFingerprint(r), proof, r.URL.RequestURI(), r.UserAgent())
	if ok {
		g.mu.Lock()
		g.cache[token] = cachedSession{websiteID: wid, username: user, fp: requestFingerprint(r), ip: clientIP(r), dayUsed: du, perDayLimit: dl, perMinLimit: ml, showLimit: showLim, checkedAt: time.Now()}
		g.mu.Unlock()
		g.rateMu.Lock()
		if b, bok := g.rates[user]; bok {
			if time.Since(b.minWindowStart) < time.Minute {
				minUsed = b.minCount
			}
		}
		g.rateMu.Unlock()
		return du, dl, minUsed, ml, showLim, true
	}
	g.mu.Lock()
	delete(g.cache, token)
	g.mu.Unlock()
	return 0, -1, 0, -1, false, false
}

func isStaticAsset(path string) bool {
	low := strings.ToLower(path)
	for _, ext := range []string{".js", ".css", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".webp", ".woff", ".woff2", ".ttf", ".ico", ".map"} {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return strings.HasPrefix(low, "/__static__/") || strings.HasPrefix(low, "/site/static/")
}

func extractSearchSubject(r *http.Request) string {
	for _, k := range []string{"q", "target", "domain", "phrase", "keyword"} {
		if v := strings.TrimSpace(r.URL.Query().Get(k)); v != "" {
			return strings.ToLower(v)
		}
	}
	if ref := strings.TrimSpace(r.Referer()); ref != "" {
		if u, err := url.Parse(ref); err == nil {
			for _, k := range []string{"q", "target", "domain", "phrase", "keyword"} {
				if v := strings.TrimSpace(u.Query().Get(k)); v != "" {
					return strings.ToLower(v)
				}
			}
		}
	}
	return ""
}

func isSemrushCountedAction(r *http.Request) (bool, string, string) {
	low := strings.ToLower(r.URL.Path)
	if isStaticAsset(low) {
		return false, "", ""
	}
	ref := strings.ToLower(r.Referer())
	if strings.Contains(ref, "/home") || low == "/home" || low == "/home/" {
		return false, "", ""
	}
	subj := extractSearchSubject(r)
	switch {
	case strings.HasPrefix(low, "/analytics/overview") && subj != "":
		return true, "Domain Overview", "domain-overview:" + subj
	case r.Method == http.MethodPost && strings.Contains(low, "/dpa/rpc") && strings.Contains(ref, "/analytics/overview") && subj != "":
		return true, "Domain Overview", "domain-overview:" + subj
	case strings.HasPrefix(low, "/analytics/keywordoverview") && subj != "":
		return true, "Keyword Overview", "keyword-overview:" + subj
	case r.Method == http.MethodPost && strings.Contains(low, "/kwogw/v2/webapi") && !strings.Contains(low, "mini-kwogw") && subj != "":
		return true, "Keyword Overview", "keyword-overview:" + subj
	case strings.HasPrefix(low, "/analytics/keywordmagic") && subj != "":
		return true, "Keyword Magic", "keyword-magic:" + subj
	case strings.HasPrefix(low, "/analytics/backlinks") && subj != "":
		return true, "Backlinks", "backlinks:" + subj
	case strings.HasPrefix(low, "/analytics/organic") && subj != "":
		return true, "Organic Research", "organic:" + subj
	case strings.HasPrefix(low, "/analytics/adwords") && subj != "":
		return true, "Advertising Research", "adwords:" + subj
	case strings.HasPrefix(low, "/analytics/gap") && subj != "":
		return true, "Gap Analysis", "gap:" + subj
	}
	return false, "", ""
}

func (g *accessGate) recordUsageAsync(websiteID int, username, action, targetPath string, perDay int) {
	if websiteID <= 0 || username == "" {
		return
	}
	go func() {
		body, _ := json.Marshal(map[string]any{
			"website_id":    websiteID,
			"username":      username,
			"action":        action,
			"target_path":   targetPath,
			"per_day_limit": perDay,
		})
		resp, err := g.client.Post(g.panelURL+"/api/internal/pool/record-usage", "application/json", bytes.NewReader(body))
		if err == nil {
			resp.Body.Close()
		}
	}()
}

func (g *accessGate) checkRateLimits(w http.ResponseWriter, r *http.Request, websiteID int, username string, panelDayUsed, perDay, perMin int) bool {
	counted, action, family := isSemrushCountedAction(r)
	if !counted {
		return true
	}
	// -1 = unlimited, 0 = blocked (0 allowed), >0 = max allowed
	if perMin == 0 {
		writeGatePage(w, http.StatusTooManyRequests, "Per-Minute Limit Reached", "Your per-minute search limit is set to 0.")
		return false
	}
	if perDay == 0 {
		writeGatePage(w, http.StatusTooManyRequests, "Daily Limit Reached", "Your daily search limit is set to 0.")
		return false
	}
	now := time.Now()
	dayKey := now.Format("2006-01-02")
	g.rateMu.Lock()
	b, ok := g.rates[username]
	if !ok {
		b = &userRateBucket{minWindowStart: now, dayKey: dayKey, recentFamily: map[string]time.Time{}}
		g.rates[username] = b
	}
	if b.recentFamily == nil {
		b.recentFamily = map[string]time.Time{}
	}
	// Deduplicate parallel RPC + HTML calls for the exact same search within 20s -> 1 search = 1 credit!
	if last, seen := b.recentFamily[family]; seen && now.Sub(last) < 20*time.Second {
		g.rateMu.Unlock()
		return true
	}
	if now.Sub(b.minWindowStart) >= time.Minute {
		b.minWindowStart = now
		b.minCount = 0
	}
	if b.dayKey != dayKey {
		b.dayKey = dayKey
		b.dayCount = 0
	}
	if panelDayUsed > b.dayCount {
		b.dayCount = panelDayUsed
	}
	if perMin > 0 && b.minCount >= perMin {
		g.rateMu.Unlock()
		writeGatePage(w, http.StatusTooManyRequests, "Slow Down", fmt.Sprintf("Per-minute limit (%d searches/min) reached. Please wait a minute and try again.", perMin))
		return false
	}
	if perDay > 0 && b.dayCount >= perDay {
		g.rateMu.Unlock()
		writeGatePage(w, http.StatusTooManyRequests, "Daily Limit Reached", fmt.Sprintf("Daily limit (%d searches/day) reached. Resets tomorrow.", perDay))
		return false
	}
	b.recentFamily[family] = now
	b.minCount++
	b.dayCount++
	g.rateMu.Unlock()
	g.recordUsageAsync(websiteID, username, action, family, perDay)
	return true
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func writeGatePage(w http.ResponseWriter, status int, title, message string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"><title>%s</title>
<style>*{box-sizing:border-box;margin:0;padding:0}body{min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;background:#eef3f8;color:#0f172a;font-family:system-ui,-apple-system,Segoe UI,sans-serif}.card{width:min(440px,100%%);background:#fff;border-radius:28px;box-shadow:0 24px 60px rgba(15,23,42,.08);padding:48px 36px 36px;text-align:center}.ring{width:78px;height:78px;margin:0 auto 22px;border-radius:50%%;background:conic-gradient(#3b82f6 0 70deg,#e7eef8 70deg 360deg);display:grid;place-items:center}.lock{width:64px;height:64px;border-radius:50%%;background:#fff;display:grid;place-items:center;font-size:26px}h1{font-size:28px;line-height:1.2;font-weight:800;letter-spacing:-.03em;margin-bottom:12px}.msg{color:#64748b;font-size:15px;line-height:1.55}.foot{margin-top:18px;color:#94a3b8;font-size:13px}</style></head>
<body><div class="card"><div class="ring"><div class="lock">&#128274;</div></div><h1>%s</h1><p class="msg">%s</p><p class="foot">A direct visit is not allowed</p></div></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(message))
}

// stripDivByClass removes balanced <div ... class="...targetClass...">...</div> blocks server-side
// so sensitive header menus (account email, logout, billing, trial) never even reach the browser HTML.
func stripDivByClass(htmlStr, targetClass string) string {
	searchFrom := 0
	for searchFrom < len(htmlStr) {
		rel := strings.Index(htmlStr[searchFrom:], targetClass)
		if rel < 0 {
			break
		}
		idx := searchFrom + rel
		openStart := strings.LastIndex(htmlStr[:idx], "<div")
		if openStart < 0 {
			searchFrom = idx + len(targetClass)
			continue
		}
		tagClose := strings.Index(htmlStr[openStart:], ">")
		if tagClose < 0 || openStart+tagClose < idx {
			searchFrom = idx + len(targetClass)
			continue
		}
		pos := openStart + tagClose + 1
		depth := 1
		for depth > 0 && pos < len(htmlStr) {
			nextOpen := strings.Index(htmlStr[pos:], "<div")
			nextClose := strings.Index(htmlStr[pos:], "</div>")
			if nextClose < 0 {
				pos = len(htmlStr)
				break
			}
			if nextOpen >= 0 && nextOpen < nextClose {
				after := pos + nextOpen + 4
				if after < len(htmlStr) && (htmlStr[after] == ' ' || htmlStr[after] == '>' || htmlStr[after] == '\t' || htmlStr[after] == '\n' || htmlStr[after] == '\r' || htmlStr[after] == '/') {
					depth++
				}
				pos = after
			} else {
				depth--
				pos = pos + nextClose + len("</div>")
			}
		}
		htmlStr = htmlStr[:openStart] + htmlStr[pos:]
		searchFrom = openStart
	}
	return htmlStr
}

// stripSemrushFooter removes the official marketing footer (Contact us / plans / copyright)
// before HTML reaches the browser.
func stripSemrushFooter(htmlStr string) string {
	htmlStr = stripDivByClass(htmlStr, "srf-layout__footer")
	searchFrom := 0
	for searchFrom < len(htmlStr) {
		lower := strings.ToLower(htmlStr)
		rel := strings.Index(lower[searchFrom:], "<footer")
		if rel < 0 {
			break
		}
		start := searchFrom + rel
		tagEndRel := strings.Index(htmlStr[start:], ">")
		if tagEndRel < 0 {
			break
		}
		openTag := htmlStr[start : start+tagEndRel+1]
		openLower := strings.ToLower(openTag)
		if !strings.Contains(openLower, "srf-footer") && !strings.Contains(openLower, `id="srf-footer"`) && !strings.Contains(openLower, `id='srf-footer'`) {
			searchFrom = start + 7
			continue
		}
		closeRel := strings.Index(lower[start:], "</footer>")
		if closeRel < 0 {
			htmlStr = htmlStr[:start]
			break
		}
		end := start + closeRel + len("</footer>")
		htmlStr = htmlStr[:start] + htmlStr[end:]
		searchFrom = start
	}
	return htmlStr
}

func injectProOverlay(body string) string {
	body = stripDivByClass(body, "snav-header__end")
	body = stripSemrushFooter(body)
	if strings.Contains(body, "data-tm-pro-overlay") {
		return body
	}
	snippet := `<style data-tm-pro-clean>.snav-header__end,#onetrust-consent-sdk,#onetrust-banner-sdk,.ot-sdk-container,.ch2,.ch2-container,#ch2-dialog,#srf-footer,footer.srf-footer,.srf-layout__footer{display:none!important;visibility:hidden!important;pointer-events:none!important;height:0!important;overflow:hidden!important}</style><script data-tm-pro-overlay>(function(){
// Keep browser cookie jar clean (official auth cookies live only in server DB)
try{document.cookie.split(";").forEach(function(c){var n=c.split("=")[0].trim();if(n&&n!=="sem_pro_session"){document.cookie=n+"=;expires=Thu, 01 Jan 1970 00:00:00 GMT;path=/";}});}catch(e){}
function cleanSemrushUI(){
  try{
    document.querySelectorAll(".snav-header__end,#srf-footer,footer.srf-footer,.srf-layout__footer").forEach(function(el){el.remove();});
    var sels=["#onetrust-consent-sdk","#onetrust-banner-sdk",".ot-sdk-container",".ch2",".ch2-container","#ch2-dialog","[data-region='c1']","[id*='cookie' i]","[class*='cookie' i]","[id*='consent' i]","[class*='consent' i]"];
    sels.forEach(function(sel){
      try{
        document.querySelectorAll(sel).forEach(function(el){
          if(!el||el.id==="tm-limit-dock"||el.id==="__smo_switcher"||el.closest("#tm-limit-dock")||el.closest("#__smo_switcher"))return;
          if(el.tagName==="BODY"||el.tagName==="HTML"||el.id==="root"||el.id==="app")return;
          el.remove();
        });
      }catch(e){}
    });
    if(document.body){
      var walk=document.createTreeWalker(document.body,NodeFilter.SHOW_TEXT,null,false);
      var node,toRemove=[];
      while(node=walk.nextNode()){
        var v=node.nodeValue||"";
        if(v.indexOf("We use cookies to run our website")!==-1||v.indexOf("Allow all cookies")!==-1){
          var p=node.parentElement;
          while(p&&p.parentElement&&p.parentElement.tagName!=="BODY"&&p.parentElement.tagName!=="HTML"){
            if(p.id==="root"||p.id==="app"||p.id==="tm-limit-dock")break;
            var st=window.getComputedStyle(p);
            if(st.position==="fixed"||st.position==="sticky"){break;}
            p=p.parentElement;
          }
          if(p&&p.tagName!=="BODY"&&p.tagName!=="HTML"&&p.id!=="root"&&p.id!=="app"&&p.id!=="tm-limit-dock"){
            toRemove.push(p);
          }
        }
      }
      toRemove.forEach(function(el){try{el.remove();}catch(e){}});
    }
  }catch(e){}
}
cleanSemrushUI();
try{new MutationObserver(cleanSemrushUI).observe(document.documentElement,{childList:true,subtree:true});}catch(e){}
setInterval(cleanSemrushUI,800);
if(window.__tmProLimitDock)return;
window.__tmProLimitDock=true;
var open=false;
function host(){
  var el=document.getElementById("tm-limit-dock");
  if(el)return el;
  el=document.createElement("div");
  el.id="tm-limit-dock";
  var root=el.attachShadow({mode:"open"});
  root.innerHTML=""
    +"<style>:host{all:initial}"
    +".tab{position:fixed;left:16px;bottom:24px;z-index:2147483646;width:48px;height:48px;border:0;border-radius:999px;background:#22c55e;color:#fff;display:grid;place-items:center;box-shadow:0 10px 24px rgba(22,163,74,.35);cursor:pointer}"
    +".tab svg{width:22px;height:22px;display:block}"
    +".tab.warn{background:#f59e0b}.tab.low{background:#ef4444}.tab.hide{opacity:0;pointer-events:none}"
    +".back{position:fixed;inset:0;z-index:2147483646;background:rgba(15,23,42,.18);opacity:0;pointer-events:none;transition:opacity .2s}"
    +".back.show{opacity:1;pointer-events:auto}"
    +".card{position:fixed;left:16px;bottom:24px;z-index:2147483647;width:236px;background:#f3fbf6;color:#14532d;border-radius:28px;box-shadow:0 22px 50px rgba(15,23,42,.18);padding:16px 16px 14px;box-sizing:border-box;font:500 14px/1.3 system-ui,sans-serif;transform:translateY(10px) scale(.96);opacity:0;pointer-events:none;transition:transform .22s ease,opacity .22s ease}"
    +".card.show{transform:none;opacity:1;pointer-events:auto}"
    +".head{display:flex;align-items:center;justify-content:space-between;margin-bottom:6px}"
    +".title{font-weight:750;font-size:15px}"
    +".x{border:0;background:#e7f6ec;color:#166534;width:28px;height:28px;border-radius:999px;cursor:pointer;font:700 16px/1 system-ui,sans-serif}"
    +".ringwrap{position:relative;width:168px;height:168px;margin:4px auto 8px}"
    +".ring{width:168px;height:168px;transform:rotate(-90deg)}"
    +".track{fill:none;stroke:#d9f3e3;stroke-width:10}"
    +".fill{fill:none;stroke:#22c55e;stroke-width:10;stroke-linecap:round;stroke-dasharray:289;stroke-dashoffset:0;transition:stroke-dashoffset .35s ease,stroke .2s}"
    +".fill.warn{stroke:#f59e0b}.fill.low{stroke:#ef4444}"
    +".center{position:absolute;inset:0;display:flex;flex-direction:column;align-items:center;justify-content:center}"
    +".num{font-size:40px;font-weight:800;letter-spacing:-.04em;color:#14532d}"
    +".sub{margin-top:2px;color:#4d7c5e;font-size:13px}"
    +".meter{background:#fff;border-radius:16px;padding:10px 12px;margin-top:8px}"
    +".meter-top{display:flex;justify-content:space-between;align-items:center;margin-bottom:8px;color:#166534;font-size:13px}"
    +".count{font-weight:750}"
    +".bar{height:6px;border-radius:999px;background:#e7f6ec;overflow:hidden}"
    +".barfill{height:100%;width:0;border-radius:999px;background:#22c55e;transition:width .35s ease}"
    +".barfill.warn{background:#f59e0b}.barfill.low{background:#ef4444}"
    +"</style>"
    +'<button class="tab" id="tm-tab" type="button" aria-label="Limits"><svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="8" fill="none" stroke="currentColor" stroke-width="2" opacity=".35"></circle><path d="M12 4a8 8 0 0 1 8 8" fill="none" stroke="currentColor" stroke-width="2.4" stroke-linecap="round"></path></svg></button>'
    +'<div class="back" id="tm-back"></div>'
    +'<aside class="card" id="tm-drawer">'
    +'<div class="head"><div class="title">Credits</div><button class="x" id="tm-close" type="button" aria-label="Close">&times;</button></div>'
    +'<div class="ringwrap"><svg class="ring" viewBox="0 0 120 120"><circle class="track" cx="60" cy="60" r="46"></circle><circle class="fill" id="tm-ring" cx="60" cy="60" r="46"></circle></svg>'
    +'<div class="center"><div class="num" id="tm-left">0</div><div class="sub" id="tm-sub">left</div></div></div>'
    +'<div class="meter"><div class="meter-top"><span>Daily</span><span class="count" id="tm-count">0 / &infin;</span></div><div class="bar"><div class="barfill" id="tm-bar"></div></div></div>'
    +'<div class="meter"><div class="meter-top"><span>Per min</span><span class="count" id="tm-mcount">0 / &infin;</span></div><div class="bar"><div class="barfill" id="tm-mbar"></div></div></div>'
    +'</aside>';
  (document.body||document.documentElement).appendChild(el);
  root.getElementById("tm-tab").addEventListener("click",function(ev){ev.stopPropagation();fetchLimits();setOpen(true);});
  root.getElementById("tm-close").addEventListener("click",function(ev){ev.stopPropagation();setOpen(false);});
  root.getElementById("tm-back").addEventListener("click",function(){setOpen(false);});
  return el;
}
function setOpen(next){
  open=next;
  var root=host().shadowRoot;
  root.getElementById("tm-drawer").classList.toggle("show",open);
  root.getElementById("tm-back").classList.toggle("show",open);
  root.getElementById("tm-tab").classList.toggle("hide",open);
}
function removeDock(){
  var el=document.getElementById("tm-limit-dock");
  if(el)el.remove();
}
function paint(d){
  if(!d)return;
  if(d.session_invalid){location.reload();return;}
  if(d.show_limit===false){removeDock();return;}
  var root=host().shadowRoot;
  var du=Number(d.day_used)||0, dl=Number(d.day_limit);
  var mu=Number(d.min_used)||0, ml=Number(d.min_limit);
  var dunlim=!(dl>=0), munlim=!(ml>=0);
  var dleft=dunlim?du:Math.max(0,dl-du);
  var dratio=dunlim?1:(dl>0?dleft/dl:0);
  var tone=dratio<=0.15?"low":(dratio<=0.35?"warn":"");
  root.getElementById("tm-tab").className="tab"+(tone?" "+tone:"")+(open?" hide":"");
  root.getElementById("tm-ring").className="fill"+(tone?" "+tone:"");
  root.getElementById("tm-ring").style.strokeDashoffset=String(289*(1-Math.max(0,Math.min(1,dratio))));
  root.getElementById("tm-left").textContent=dunlim?"∞":String(dleft);
  root.getElementById("tm-sub").textContent=dunlim?"unlimited":"left";
  root.getElementById("tm-count").textContent=dunlim?(du+" / ∞"):(du+" / "+dl);
  var dbar=root.getElementById("tm-bar");
  dbar.className="barfill"+(tone?" "+tone:"");
  dbar.style.width=(dunlim?100:(dl>0?Math.min(100,(du/dl)*100):100))+"%";
  root.getElementById("tm-mcount").textContent=munlim?(mu+" / ∞"):(mu+" / "+ml);
  var mbar=root.getElementById("tm-mbar");
  mbar.style.width=(munlim?100:(ml>0?Math.min(100,(mu/ml)*100):100))+"%";
}
function fetchLimits(){
  var proof="missing";
  try{proof=localStorage.getItem("tm_pro_dev_proof")||"missing";}catch(e){}
  fetch("/__pro_limits",{credentials:"same-origin",headers:{"X-Device-Proof":proof}})
    .then(function(r){if(r.status===401){location.reload();return null;}return r.json();})
    .then(paint).catch(function(){});
}
if(document.readyState==="loading"){document.addEventListener("DOMContentLoaded",fetchLimits);}else{fetchLimits();}
})();</script>`
	low := strings.ToLower(body)
	if idx := strings.Index(low, "</head>"); idx >= 0 {
		return body[:idx] + snippet + body[idx:]
	}
	if idx := strings.LastIndex(low, "</body>"); idx >= 0 {
		return body[:idx] + snippet + body[idx:]
	}
	return body + snippet
}
