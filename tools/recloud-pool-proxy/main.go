package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type poolSlot struct {
	ID          int    `json:"id"`
	Label       string `json:"label"`
	UpstreamURL string `json:"upstream_url"`
	Cookie      string `json:"cookie"`
	Proxy       string `json:"proxy"`
	Status      string `json:"status"`
	ActiveUsers int    `json:"active_users"`
}

type slotManager struct {
	panelURL     string
	defWebsiteID string
	mu           sync.RWMutex
	slots        []poolSlot
	fetchedAt    time.Time
	rr           int
	client       *http.Client
}

func newSlotManager(panelURL, defWid string) *slotManager {
	return &slotManager{
		panelURL:     strings.TrimRight(panelURL, "/"),
		defWebsiteID: strings.TrimSpace(defWid),
		client:       &http.Client{Timeout: 10 * time.Second},
	}
}

func (sm *slotManager) refresh(host string, force bool) ([]poolSlot, error) {
	sm.mu.RLock()
	if !force && len(sm.slots) > 0 && time.Since(sm.fetchedAt) < 5*time.Second {
		out := append([]poolSlot(nil), sm.slots...)
		sm.mu.RUnlock()
		return out, nil
	}
	sm.mu.RUnlock()

	q := url.Values{}
	if sm.defWebsiteID != "" {
		q.Set("website_id", sm.defWebsiteID)
	} else {
		h := strings.Split(strings.TrimSpace(host), ":")[0]
		q.Set("host", h)
	}
	resp, err := sm.client.Get(sm.panelURL + "/api/internal/recloud-pool/slots?" + q.Encode())
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var res struct {
		OK    bool       `json:"ok"`
		Slots []poolSlot `json:"slots"`
		Error string     `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return nil, err
	}
	if !res.OK {
		return nil, fmt.Errorf("panel error: %s", res.Error)
	}
	sm.mu.Lock()
	sm.slots = res.Slots
	sm.fetchedAt = time.Now()
	sm.mu.Unlock()
	return res.Slots, nil
}

func (sm *slotManager) fetchSlotByID(id int) (poolSlot, error) {
	if id <= 0 {
		return poolSlot{}, fmt.Errorf("invalid slot id")
	}
	resp, err := sm.client.Get(sm.panelURL + "/api/internal/recloud-pool/slot?id=" + strconv.Itoa(id))
	if err != nil {
		return poolSlot{}, err
	}
	defer resp.Body.Close()
	var res struct {
		OK    bool     `json:"ok"`
		Slot  poolSlot `json:"slot"`
		Error string   `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&res); err != nil {
		return poolSlot{}, err
	}
	if !res.OK || res.Slot.ID == 0 {
		return poolSlot{}, fmt.Errorf("slot unavailable: %s", res.Error)
	}
	return res.Slot, nil
}

func (sm *slotManager) bindSessionSlot(sessionToken string, slot poolSlot) {
	tok := strings.TrimSpace(sessionToken)
	if tok == "" || slot.ID <= 0 || strings.TrimSpace(slot.Label) == "" {
		return
	}
	body, _ := json.Marshal(map[string]any{
		"session_token": tok,
		"slot_id":       slot.ID,
		"label":         slot.Label,
	})
	resp, err := sm.client.Post(sm.panelURL+"/api/internal/recloud-pool/bind-session-slot", "application/json", bytes.NewReader(body))
	if err != nil {
		return
	}
	io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
}

func (sm *slotManager) pickSlot(host string, preferredID int, forcePreferred bool) (poolSlot, []poolSlot, error) {
	slots, err := sm.refresh(host, false)
	if err != nil || len(slots) == 0 {
		slots, err = sm.refresh(host, true)
		if err != nil {
			return poolSlot{}, nil, err
		}
		if len(slots) == 0 {
			return poolSlot{}, nil, fmt.Errorf("no healthy recloud servers with cookies configured")
		}
	}
	if preferredID > 0 {
		for _, s := range slots {
			if s.ID == preferredID {
				return s, slots, nil
			}
		}
		// Manual pick: keep serving that slot even while it is cooled for new RR users.
		if forcePreferred {
			if sticky, serr := sm.fetchSlotByID(preferredID); serr == nil && sticky.ID == preferredID {
				return sticky, slots, nil
			}
		}
	}
	sm.mu.Lock()
	idx := sm.rr % len(slots)
	sm.rr++
	sm.mu.Unlock()
	return slots[idx], slots, nil
}

func sessionTokenFromRequest(r *http.Request) string {
	if c, err := r.Cookie("rcp_session"); err == nil {
		return strings.TrimSpace(c.Value)
	}
	return ""
}

func isManualSticky(r *http.Request) bool {
	c, err := r.Cookie("rcp_sticky")
	return err == nil && strings.TrimSpace(c.Value) == "1"
}

func setSlotCookies(w http.ResponseWriter, slotID int, manualSticky bool) {
	http.SetCookie(w, &http.Cookie{Name: "rcp_slot", Value: strconv.Itoa(slotID), Path: "/", HttpOnly: true, MaxAge: 86400})
	if manualSticky {
		http.SetCookie(w, &http.Cookie{Name: "rcp_sticky", Value: "1", Path: "/", HttpOnly: true, MaxAge: 86400})
	}
}

func clearStickyCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: "rcp_sticky", Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
}

// rcp_hop breaks ERR_TOO_MANY_REDIRECTS when several slots are busy/logged-out in a row.
const rcpHopCookie = "rcp_hop"
const rcpHopMax = 2

func rcpHopCount(r *http.Request) int {
	c, err := r.Cookie(rcpHopCookie)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(c.Value))
	if n < 0 {
		return 0
	}
	return n
}

func bumpRcpHop(w http.ResponseWriter, cur int) {
	http.SetCookie(w, &http.Cookie{Name: rcpHopCookie, Value: strconv.Itoa(cur + 1), Path: "/", HttpOnly: true, MaxAge: 60})
}

func clearRcpHop(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{Name: rcpHopCookie, Value: "", Path: "/", HttpOnly: true, MaxAge: -1})
}

// redirectToSlotOrStop sets the next slot cookie and 302s, unless hop limit is hit
// (then shows a stop page so Chrome does not ERR_TOO_MANY_REDIRECTS).
func redirectToSlotOrStop(w http.ResponseWriter, r *http.Request, next poolSlot, stopTitle, stopMsg string) {
	hops := rcpHopCount(r)
	if hops >= rcpHopMax {
		clearStickyCookie(w)
		setSlotCookies(w, next.ID, false)
		clearRcpHop(w)
		log.Printf("[RCP] hop limit reached — stop redirect loop at slot=%d (%s)", next.ID, next.Label)
		writeSimplePage(w, http.StatusServiceUnavailable, stopTitle, stopMsg)
		return
	}
	bumpRcpHop(w, hops)
	clearStickyCookie(w)
	setSlotCookies(w, next.ID, false)
	http.Redirect(w, r, r.URL.RequestURI(), http.StatusFound)
}

func (sm *slotManager) failover(host string, failedID int, kind, reason string) (poolSlot, error) {
	body, _ := json.Marshal(map[string]any{
		"slot_id": failedID,
		"kind":    kind,
		"reason":  reason,
	})
	resp, err := sm.client.Post(sm.panelURL+"/api/internal/recloud-pool/failover", "application/json", bytes.NewReader(body))
	if err != nil {
		return poolSlot{}, err
	}
	defer resp.Body.Close()
	var res struct {
		OK    bool     `json:"ok"`
		Slot  poolSlot `json:"slot"`
		Error string   `json:"error"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&res)
	_, _ = sm.refresh(host, true)
	if !res.OK || res.Slot.ID == 0 {
		return poolSlot{}, fmt.Errorf("no healthy backup server left (%s)", res.Error)
	}
	return res.Slot, nil
}

// parseCookieHeader supports raw "a=1; b=2", JSON array [{"name":"a","value":"1"}], and GoAuto {"cookies":[...]}.
func parseCookieHeader(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	type ck struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	if strings.HasPrefix(s, "{") {
		var wrap struct {
			Cookies []ck `json:"cookies"`
		}
		if json.Unmarshal([]byte(s), &wrap) == nil && len(wrap.Cookies) > 0 {
			parts := make([]string, 0, len(wrap.Cookies))
			for _, c := range wrap.Cookies {
				if strings.TrimSpace(c.Name) != "" {
					parts = append(parts, strings.TrimSpace(c.Name)+"="+c.Value)
				}
			}
			return strings.Join(parts, "; ")
		}
	}
	if strings.HasPrefix(s, "[") {
		var arr []ck
		if json.Unmarshal([]byte(s), &arr) == nil && len(arr) > 0 {
			parts := make([]string, 0, len(arr))
			for _, c := range arr {
				if strings.TrimSpace(c.Name) != "" {
					parts = append(parts, strings.TrimSpace(c.Name)+"="+c.Value)
				}
			}
			return strings.Join(parts, "; ")
		}
	}
	return s
}

func normalizeProxyAddr(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if strings.Contains(p, "://") {
		return p
	}
	parts := strings.Split(p, ":")
	if len(parts) == 4 {
		return fmt.Sprintf("http://%s:%s@%s:%s", url.QueryEscape(parts[2]), url.QueryEscape(parts[3]), parts[0], parts[1])
	}
	return "http://" + p
}

func isDocumentNav(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if r.Header.Get("Sec-Fetch-Mode") == "navigate" || r.Header.Get("Sec-Fetch-Dest") == "document" {
		return true
	}
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "text/html")
}

func isSemrushLoggedOutHTML(body []byte) (bool, string) {
	// Never match generic phrases inside <script> i18n JSON bundles on logged-in Semrush pages!
	// Only match explicit logged-out <title> or guest landing page markers.
	if len(body) == 0 {
		return false, ""
	}
	low := strings.ToLower(string(body))
	if strings.Contains(low, "<title>semrush - online marketing can be easy") ||
		strings.Contains(low, "<title>log in to semrush") ||
		strings.Contains(low, "<title>sign in - semrush") ||
		strings.Contains(low, `setdefaults("user_type", "unlogged")`) ||
		strings.Contains(low, `"usertype": "unlogged"`) ||
		(strings.Contains(low, ">start for free<") && strings.Contains(low, ">log in<")) {
		return true, "semrush_guest:unlogged"
	}
	return false, ""
}

// stripHTMLNoise drops style/script so CSS content:"please try with another server"
// (injected on healthy Nox Semrush pages) cannot look like a capacity page.
func stripHTMLNoise(low string) string {
	for _, tag := range []string{"script", "style", "noscript"} {
		for {
			start := strings.Index(low, "<"+tag)
			if start < 0 {
				break
			}
			endTag := "</" + tag + ">"
			end := strings.Index(low[start:], endTag)
			if end < 0 {
				low = low[:start]
				break
			}
			low = low[:start] + " " + low[start+end+len(endTag):]
		}
	}
	return low
}

// isSemrushServerBusyHTML is a recloud/upstream capacity or maintenance page — NOT provider logout.
// Cooldown + switch server; never trigger cookie automation (30s silent probe recovers).
func isSemrushServerBusyHTML(body []byte) (bool, string) {
	if len(body) == 0 {
		return false, ""
	}
	low := stripHTMLNoise(strings.ToLower(string(body)))
	switch {
	case strings.Contains(low, "server under maintenance"),
		strings.Contains(low, "currently under maintenance"),
		strings.Contains(low, "switch server on dashboard"),
		strings.Contains(low, "switch to another available server"):
		return true, "semrush_busy:server_under_maintenance"
	case strings.Contains(low, "please try with another server"),
		strings.Contains(low, "try with another server"):
		return true, "semrush_busy:try_another_server"
	default:
		return false, ""
	}
}

// isMarkhorOneMomentHTML is Markhor's browser bot-proof interstitial.
// It embeds "please log in" / "signed out" strings in JS fallbacks — NOT a dead session.
// Pass through to the browser; never failover or mark provider_expired.
func isMarkhorOneMomentHTML(body []byte) bool {
	if len(body) == 0 || len(body) > 64<<10 {
		return false
	}
	low := strings.ToLower(string(body))
	return strings.Contains(low, `data-mh-bl="1"`) ||
		strings.Contains(low, "data-mh-bl='1'") ||
		strings.Contains(low, "<title>one moment</title>") ||
		strings.Contains(low, `id="mh-bl-wait"`)
}

var (
	accesstoolAbsRE    = regexp.MustCompile(`(?i)https?://(?:[a-z0-9-]+\.)*accesstool\.in`)
	accesstoolRelRE    = regexp.MustCompile(`(?i)//(?:[a-z0-9-]+\.)*accesstool\.in`)
	accesstoolEscRE    = regexp.MustCompile(`(?i)https?:\\/\\/(?:[a-z0-9-]+\.)*accesstool\.in`)
	accesstoolEscRelRE = regexp.MustCompile(`(?i)\\/\\/(?:[a-z0-9-]+\.)*accesstool\.in`)
	// Accesstool gateway JS keeps the upstream host as a bare quoted string (H="semnew.accesstool.in").
	accesstoolBareRE = regexp.MustCompile(`(?i)(["'])((?:[a-z0-9-]+\.)*accesstool\.in)(["'])`)
)

func escapeURLSlashes(s string) string {
	return strings.ReplaceAll(s, "/", `\/`)
}

func rewriteUpstreamText(s, upBase, upHost, publicOrigin, publicHost string) string {
	staticPrefix := cdnPrefixForUpstream(upHost)
	cdnPrefix := "/cdn-proxy"
	if staticPrefix == "/__sproxy__" {
		// Accesstool uses __cproxy__ for cdn.semrush.com (when present).
		cdnPrefix = "/__cproxy__"
	}
	escPublic := escapeURLSlashes(publicOrigin)
	escHost := escapeURLSlashes("//" + publicHost)
	oldnew := []string{
		"https://www.semrush.com", publicOrigin,
		"http://www.semrush.com", publicOrigin,
		"//www.semrush.com", "//" + publicHost,
		`\/www.semrush.com\/`, `\/` + publicHost + `\/`,
		"https://static.semrush.com", publicOrigin + staticPrefix,
		"http://static.semrush.com", publicOrigin + staticPrefix,
		"//static.semrush.com", "//" + publicHost + staticPrefix,
		`\/static.semrush.com\/`, `\/` + publicHost + `\/` + strings.TrimPrefix(staticPrefix, "/") + `\/`,
		"https://cdn.semrush.com", publicOrigin + cdnPrefix,
		"http://cdn.semrush.com", publicOrigin + cdnPrefix,
		"//cdn.semrush.com", "//" + publicHost + cdnPrefix,
		`\/cdn.semrush.com\/`, `\/` + publicHost + `\/` + strings.TrimPrefix(cdnPrefix, "/") + `\/`,
		"https://secure.semrush.com", publicOrigin + "/secure-proxy",
		"http://secure.semrush.com", publicOrigin + "/secure-proxy",
		"//secure.semrush.com", "//" + publicHost + "/secure-proxy",
		`\/secure.semrush.com\/`, `\/` + publicHost + `\/secure-proxy\/`,
		"https://ai-visibility-index.semrush.com", publicOrigin + "/ai-proxy",
		"http://ai-visibility-index.semrush.com", publicOrigin + "/ai-proxy",
		"//ai-visibility-index.semrush.com", "//" + publicHost + "/ai-proxy",
		`\/ai-visibility-index.semrush.com\/`, `\/` + publicHost + `\/ai-proxy\/`,
		"https://static.accesstool.in", publicOrigin + staticPrefix,
		"http://static.accesstool.in", publicOrigin + staticPrefix,
		"//static.accesstool.in", "//" + publicHost + staticPrefix,
	}
	if strings.TrimSpace(upBase) != "" {
		oldnew = append([]string{upBase, publicOrigin, escapeURLSlashes(upBase), escPublic}, oldnew...)
	}
	if h := strings.TrimSpace(upHost); h != "" {
		oldnew = append([]string{
			"https://" + h, publicOrigin,
			"http://" + h, publicOrigin,
			"//" + h, "//" + publicHost,
			`https:\/\/` + h, escPublic,
			`http:\/\/` + h, escPublic,
			`\/\/` + h, escHost,
		}, oldnew...)
	}
	out := strings.NewReplacer(oldnew...).Replace(s)
	// Catch any remaining *accesstool.in hosts (HTML + JSON-escaped + bare quoted host).
	out = accesstoolAbsRE.ReplaceAllString(out, publicOrigin)
	out = accesstoolRelRE.ReplaceAllString(out, "//"+publicHost)
	out = accesstoolEscRE.ReplaceAllString(out, escPublic)
	out = accesstoolEscRelRE.ReplaceAllString(out, escHost)
	out = accesstoolBareRE.ReplaceAllStringFunc(out, func(m string) string {
		sub := accesstoolBareRE.FindStringSubmatch(m)
		if len(sub) < 4 || sub[1] != sub[3] {
			return m
		}
		return sub[1] + publicHost + sub[3]
	})
	if h := strings.TrimSpace(upHost); h != "" && !strings.EqualFold(h, publicHost) {
		out = strings.ReplaceAll(out, `"`+h+`"`, `"`+publicHost+`"`)
		out = strings.ReplaceAll(out, `'`+h+`'`, `'`+publicHost+`'`)
	}
	return out
}

func isLoggedOutBody(body []byte) (bool, string) {
	if len(body) == 0 || len(body) > 16384 {
		return false, ""
	}
	low := strings.ToLower(string(body))
	for _, phrase := range []string{
		"session expired",
		"access again from dashboard",
		"please login",
		"please log in",
		"login required",
		"invalid session",
		"token expired",
		"not logged in",
		"access denied",
		"direct visit is not allowed",
	} {
		if strings.Contains(low, phrase) {
			return true, "body:" + phrase
		}
	}
	return false, ""
}

func isUpstreamAuthFailure(r *http.Request, upHost string, status int, loc string) (bool, string) {
	if status >= 300 && status < 400 && strings.TrimSpace(loc) != "" {
		low := strings.ToLower(loc)
		for _, bad := range []string{"/login", "/sso/", "/signin", "wp-login", "/amember/", "/member/login", "/protect/new-rewrite", "/protect/"} {
			if strings.Contains(low, bad) {
				return true, "redirect_auth:" + loc
			}
		}
		if lu, err := url.Parse(loc); err == nil && lu.Host != "" {
			lh := strings.ToLower(lu.Host)
			uh := strings.ToLower(upHost)
			// Same-provider Markhor portal/tool hops are normal SSO — not cookie death.
			markhorFamily := (strings.HasSuffix(uh, ".markhorseotool.com") || uh == "markhorseotool.com") &&
				(strings.HasSuffix(lh, ".markhorseotool.com") || lh == "markhorseotool.com")
			if lh != uh && !strings.HasSuffix(lh, ".semrush.com") && lh != "semrush.com" && !markhorFamily {
				return true, "redirect_external_host:" + lh
			}
		}
	}
	if isDocumentNav(r) && (status == http.StatusUnauthorized || status == http.StatusBadGateway || status == http.StatusServiceUnavailable) {
		return true, fmt.Sprintf("doc_http_%d", status)
	}
	return false, ""
}

func forwardToSlot(r *http.Request, bodyBytes []byte, slot poolSlot) (*http.Response, error) {
	base := strings.TrimRight(slot.UpstreamURL, "/")
	uBase, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	targetURL := base + r.URL.RequestURI()
	var bodyReader io.Reader
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	for k, vals := range r.Header {
		lk := strings.ToLower(k)
		if lk == "host" || lk == "cookie" || lk == "accept-encoding" || lk == "connection" || lk == "content-length" ||
			lk == "x-real-ip" || lk == "forwarded" || lk == "via" || lk == "true-client-ip" ||
			strings.HasPrefix(lk, "x-forwarded-") || strings.HasPrefix(lk, "cf-") || strings.HasPrefix(lk, "x-device-") {
			continue
		}
		for _, v := range vals {
			if lk == "referer" {
				v = strings.ReplaceAll(v, "https://"+r.Host, base)
				v = strings.ReplaceAll(v, "http://"+r.Host, base)
			}
			upReq.Header.Add(k, v)
		}
	}
	upReq.Host = uBase.Host
	upReq.Header.Set("Host", uBase.Host)
	upReq.Header.Set("Origin", base)
	cookieHdr := parseCookieHeader(slot.Cookie)
	if isMarkhorUpstream(slot.UpstreamURL) {
		cookieHdr = prepareMarkhorUpstreamCookie(r.Context(), r, slot)
	}
	upReq.Header.Set("Cookie", cookieHdr)
	if upReq.Header.Get("User-Agent") == "" {
		upReq.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	}

	tr := &http.Transport{
		Proxy:               http.ProxyFromEnvironment,
		MaxIdleConns:        100,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	if p := normalizeProxyAddr(slot.Proxy); p != "" {
		if pu, perr := url.Parse(p); perr == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   45 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client.Do(upReq)
}

func injectCDNRewriteHead(body, staticPrefix, cdnPrefix string) string {
	if strings.Contains(body, "data-tm-rcp-cdn") {
		return body
	}
	if staticPrefix == "" {
		staticPrefix = "/static-proxy"
	}
	if cdnPrefix == "" {
		cdnPrefix = "/cdn-proxy"
	}
	snippet := `<script data-tm-rcp-cdn>(function(){
if(window.__tmRcpCdnRewrite)return;window.__tmRcpCdnRewrite=true;
var SP=` + strconv.Quote(staticPrefix) + `,CP=` + strconv.Quote(cdnPrefix) + `;
function rw(u){
  if(typeof u!=="string"||!u)return u;
  return u
    .replace(/^https?:\/\/(?:[a-z0-9-]+\.)*accesstool\.in/i,location.origin)
    .replace(/^\/\/(?:[a-z0-9-]+\.)*accesstool\.in/i,"//"+location.host)
    .replace(/^https?:\/\/www\.semrush\.com/i,location.origin)
    .replace(/^\/\/www\.semrush\.com/i,"//"+location.host)
    .replace(/^https?:\/\/static\.semrush\.com/i,location.origin+SP)
    .replace(/^\/\/static\.semrush\.com/i,"//"+location.host+SP)
    .replace(/^https?:\/\/cdn\.semrush\.com/i,location.origin+CP)
    .replace(/^\/\/cdn\.semrush\.com/i,"//"+location.host+CP)
    .replace(/^https?:\/\/secure\.semrush\.com/i,location.origin+"/secure-proxy")
    .replace(/^\/\/secure\.semrush\.com/i,"//"+location.host+"/secure-proxy")
    .replace(/^https?:\/\/ai-visibility-index\.semrush\.com/i,location.origin+"/ai-proxy")
    .replace(/^\/\/ai-visibility-index\.semrush\.com/i,"//"+location.host+"/ai-proxy");
}
try{
  if(typeof window.__sm2mfp==="string") window.__sm2mfp=rw(window.__sm2mfp);
  var _mfp=window.__sm2mfp;
  Object.defineProperty(window,"__sm2mfp",{
    configurable:true,
    get:function(){return _mfp;},
    set:function(v){_mfp=rw(v);}
  });
}catch(e){}
var of=window.fetch;
if(of){
  window.fetch=function(input,init){
    if(typeof input==="string")input=rw(input);
    else if(input&&typeof input.url==="string"){
      var nu=rw(input.url);
      if(nu!==input.url)input=new Request(nu,input);
    }
    return of.call(this,input,init);
  };
}
var oo=XMLHttpRequest.prototype.open;
XMLHttpRequest.prototype.open=function(m,u){
  arguments[1]=rw(u);
  return oo.apply(this,arguments);
};
})();</script>`
	low := strings.ToLower(body)
	if idx := strings.Index(low, "<head>"); idx != -1 {
		insert := idx + len("<head>")
		return body[:insert] + snippet + body[insert:]
	}
	if idx := strings.Index(low, "<head "); idx != -1 {
		if end := strings.Index(body[idx:], ">"); end != -1 {
			insert := idx + end + 1
			return body[:insert] + snippet + body[insert:]
		}
	}
	return snippet + body
}

func injectSwitcherOverlay(body string) string {
	if strings.Contains(body, "data-tm-rcp-switcher") {
		return body
	}
	snippet := `<style data-tm-rcp-clean>.snav-header__end,#mughal-badge,#onetrust-consent-sdk,#onetrust-banner-sdk,.ot-sdk-container,.ch2,.ch2-container,#ch2-dialog{display:none!important;visibility:hidden!important;pointer-events:none!important}</style><script data-tm-rcp-switcher>(function(){
var reportedLogout=false;
var reportedBusy=false;
function cleanUI(){
  try{document.querySelectorAll(".snav-header__end,#mughal-badge").forEach(function(e){e.remove();});}catch(e){}
  if(!document.body)return;
  var txt=(document.body.innerText||"").toLowerCase().replace(/\u2019/g,"'");
  var pth=(location.pathname||"").toLowerCase();
  if(!reportedBusy){
    // Visible text only (never innerHTML — our own script strings would self-match).
    // Split needles so this script source cannot poison detection.
    // Skip Nox CSS content:"please try with another…" (not in innerText as page copy).
    var n1="server under"+" maintenance";
    var n2="currently under"+" maintenance";
    var n3="switch server on"+" dashboard";
    var n4="switch to another available"+" server";
    var isBusy=txt.indexOf(n1)!==-1||txt.indexOf(n2)!==-1||txt.indexOf(n3)!==-1||txt.indexOf(n4)!==-1;
    if(isBusy){
      reportedBusy=true;
      fetch("/__rcp_report_logged_out",{method:"POST",credentials:"same-origin",headers:{"Content-Type":"application/json"},body:JSON.stringify({reason:"semrush_busy:server_under_maintenance"})})
        .then(function(r){return r.json();})
        .then(function(d){if(d&&d.switched){location.replace(location.pathname+(location.search||"")+(location.hash||""));}})
        .catch(function(){});
      return;
    }
  }
  if(!reportedLogout){
    var isGuest=
      pth.indexOf("/free-tools")===0||
      pth.indexOf("/login")===0||
      pth.indexOf("/signup")===0||
      txt.indexOf("register to get 10 free requests")!==-1||
      (txt.indexOf("create account")!==-1&&txt.indexOf("already have an account?")!==-1)||
      (txt.indexOf("already registered?")!==-1&&txt.indexOf("log in")!==-1)||
      (txt.indexOf("log in")!==-1&&txt.indexOf("start for free")!==-1)||
      txt.indexOf("don't have a semrush account?")!==-1||
      (txt.indexOf("sign in with google")!==-1&&txt.indexOf("forgot your password?")!==-1);
    if(isGuest){
      reportedLogout=true;
      fetch("/__rcp_report_logged_out",{method:"POST",credentials:"same-origin",headers:{"Content-Type":"application/json"},body:JSON.stringify({reason:"spa_guest_login_screen"})})
        .then(function(r){return r.json();})
        .then(function(d){if(d&&d.switched){location.reload();}})
        .catch(function(){});
    }
  }
}
cleanUI();
setTimeout(cleanUI,800);
setTimeout(cleanUI,2000);
try{new MutationObserver(cleanUI).observe(document.documentElement,{childList:true,subtree:true});}catch(e){}
if(window.__tmRcpSwitcher)return;
window.__tmRcpSwitcher=true;
function mount(){
  var el=document.getElementById("tm-rcp-switcher");
  if(el)return el;
  el=document.createElement("div");
  el.id="tm-rcp-switcher";
  var root=el.attachShadow({mode:"open"});
  root.innerHTML=""
    +"<style>:host{all:initial}"
    +".wrap{position:fixed;top:12px;right:16px;z-index:2147483647;font:600 13px/1.2 system-ui,-apple-system,sans-serif}"
    +".btn{display:flex;align-items:center;gap:8px;padding:7px 12px;border-radius:999px;border:1px solid #d1fae5;background:#ffffff;color:#065f46;box-shadow:0 8px 24px rgba(15,23,42,.14);cursor:pointer;font:600 13px/1 system-ui,sans-serif}"
    +".btn:hover{background:#f0fdf4}"
    +".dot{width:8px;height:8px;border-radius:999px;background:#22c55e;flex:none}"
    +".menu{position:absolute;top:40px;right:0;min-width:170px;background:#fff;border:1px solid #e2e8f0;border-radius:14px;box-shadow:0 16px 40px rgba(15,23,42,.18);padding:6px;display:none}"
    +".menu.open{display:block}"
    +".item{display:flex;align-items:center;justify-content:space-between;width:100%;border:0;background:transparent;padding:8px 10px;border-radius:9px;cursor:pointer;color:#0f172a;font:500 13px/1.2 system-ui,sans-serif;text-align:left}"
    +".item:hover{background:#f1f5f9}"
    +".item.active{background:#ecfdf5;color:#065f46;font-weight:700}"
    +".toast{position:fixed;top:58px;right:16px;z-index:2147483647;background:#fef2f2;color:#991b1b;border:1px solid #fecaca;padding:9px 13px;border-radius:12px;font:600 12.5px/1.3 system-ui,sans-serif;box-shadow:0 10px 25px rgba(15,23,42,.12);display:none}"
    +".toast.show{display:block}"
    +"</style>"
    +'<div class="wrap"><button class="btn" id="rcp-btn" type="button"><span class="dot"></span><span id="rcp-cur">Server</span><span>▾</span></button><div class="menu" id="rcp-menu"></div></div>'
    +'<div class="toast" id="rcp-toast"></div>';
  (document.body||document.documentElement).appendChild(el);
  var btn=root.getElementById("rcp-btn"), menu=root.getElementById("rcp-menu");
  btn.addEventListener("click",function(ev){ev.stopPropagation();menu.classList.toggle("open");load();});
  document.addEventListener("click",function(){menu.classList.remove("open");});
  return el;
}
function showToast(msg){
  var root=mount().shadowRoot, t=root.getElementById("rcp-toast");
  t.textContent=msg; t.classList.add("show");
  setTimeout(function(){t.classList.remove("show");},3500);
}
function load(){
  fetch("/__rcp_status",{credentials:"same-origin"}).then(function(r){return r.json();}).then(function(d){
    if(!d||!d.slots)return;
    var root=mount().shadowRoot;
    root.getElementById("rcp-cur").textContent=d.current_label||"Server";
    var menu=root.getElementById("rcp-menu");
    menu.innerHTML="";
    d.slots.forEach(function(s){
      var b=document.createElement("button");
      b.type="button";
      b.className="item"+(s.id===d.current_id?" active":"");
      b.innerHTML='<span>'+s.label+'</span>'+(s.id===d.current_id?'<span>✓</span>':'');
      b.addEventListener("click",function(ev){
        ev.stopPropagation();
        menu.classList.remove("open");
        if(s.id===d.current_id)return;
        fetch("/__rcp_switch",{method:"POST",credentials:"same-origin",headers:{"Content-Type":"application/json"},body:JSON.stringify({slot_id:s.id})})
          .then(function(r){return r.json();})
          .then(function(res){
            if(res.switched){
              if(res.warning){showToast(res.warning);setTimeout(function(){location.reload();},900);}
              else{location.reload();}
            }else{
              showToast(res.error||"Account problem — unable to switch");
              load();
            }
          }).catch(function(){showToast("Switch failed");});
      });
      menu.appendChild(b);
    });
  }).catch(function(){});
}
if(document.readyState==="loading"){document.addEventListener("DOMContentLoaded",load);}else{load();}
})();</script>`
	if idx := strings.LastIndex(strings.ToLower(body), "</body>"); idx != -1 {
		return body[:idx] + snippet + body[idx:]
	}
	return body + snippet
}

func writeSimplePage(w http.ResponseWriter, status int, title, msg string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"><title>%s</title>
<style>*{box-sizing:border-box;margin:0;padding:0}body{min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;background:#eef3f8;color:#0f172a;font-family:system-ui,-apple-system,Segoe UI,sans-serif}.card{width:min(440px,100%%);background:#fff;border-radius:28px;box-shadow:0 24px 60px rgba(15,23,42,.08);padding:48px 36px 36px;text-align:center}.ring{width:78px;height:78px;margin:0 auto 22px;border-radius:50%%;background:conic-gradient(#3b82f6 0 70deg,#e7eef8 70deg 360deg);display:grid;place-items:center}.lock{width:64px;height:64px;border-radius:50%%;background:#fff;display:grid;place-items:center;font-size:26px}h1{font-size:28px;line-height:1.2;font-weight:800;letter-spacing:-.03em;margin-bottom:12px}.msg{color:#64748b;font-size:15px;line-height:1.55}.foot{margin-top:18px;color:#94a3b8;font-size:13px}</style></head>
<body><div class="card"><div class="ring"><div class="lock">&#128274;</div></div><h1>%s</h1><p class="msg">%s</p><p class="foot">Please try again in a moment</p></div></body></html>`,
		html.EscapeString(title), html.EscapeString(title), html.EscapeString(msg))
}

func main() {
	addr := strings.TrimSpace(os.Getenv("RECLOUD_POOL_ADDR"))
	if addr == "" {
		addr = "127.0.0.1:8096"
	}
	panelURL := strings.TrimSpace(os.Getenv("PANEL_API_URL"))
	if panelURL == "" {
		panelURL = "http://127.0.0.1:18090"
	}
	defWid := strings.TrimSpace(os.Getenv("RECLOUD_POOL_WEBSITE_ID"))
	expectedWid, _ := strconv.Atoi(defWid)
	gateEnabled := true
	if v := strings.TrimSpace(os.Getenv("REQUIRE_ACCESS_GATE")); v != "" {
		gateEnabled = strings.EqualFold(v, "true") || v == "1"
	}
	gate := newAccessGate(panelURL, gateEnabled, expectedWid)
	sm := newSlotManager(panelURL, defWid)
	initStaticCache()

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		prefID := 0
		if c, err := r.Cookie("rcp_slot"); err == nil {
			prefID, _ = strconv.Atoi(strings.TrimSpace(c.Value))
		}
		manualSticky := isManualSticky(r)

		if r.URL.Path == "/access" || strings.HasPrefix(r.URL.Path, "/access/") {
			gate.handleAccess(w, r)
			return
		}
		if r.URL.Path == "/__rcp_device_bind" || r.URL.Path == "/__rcp_bind" {
			gate.handleDeviceBind(w, r)
			return
		}
		if r.URL.Path == "/__rcp_limits" || r.URL.Path == "/__rcp_usage" {
			dayUsed, dayLim, minUsed, minLim, showLimit, valid := gate.getUsageSnapshot(r)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":          valid,
				"day_used":    dayUsed,
				"day_limit":   dayLim,
				"min_used":    minUsed,
				"min_limit":   minLim,
				"show_limit":  showLimit,
				"daily_used":  dayUsed,
				"daily_limit": dayLim,
			})
			return
		}

		// Access gate: fingerprint + device proof + no cookie-share / no recloud
		if gate != nil && !gate.requireSession(w, r) {
			return
		}

		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		publicOriginEarly := scheme + "://" + r.Host
		if r.Method == http.MethodOptions {
			setProxyCorsHeaders(w, r)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Direct Semrush CDN hop (non-accesstool). Accesstool MF assets stay on /__sproxy__.
		if !isAccesstoolSproxyPath(r.URL.Path) {
			if serveSemrushCDN(w, r, publicOriginEarly, r.Host) {
				return
			}
		}

		// Block account / billing / logout surfaces (anti-recloud / info leak)
		reqPathLower := strings.ToLower(r.URL.Path)
		blockedPaths := []string{
			"/accounts/profile",
			"/accounts/subscription-info",
			"/accounts/notifications",
			"/accounts/queries",
			"/accounts/activities",
			"/accounts/tokens",
			"/company/beta-tester-club",
			"/enterprise",
			"/corporate/account",
			"/billing-admin",
			"/sso/logout",
			"/login",
			"/signup",
		}
		for _, bp := range blockedPaths {
			if reqPathLower == bp || strings.HasPrefix(reqPathLower, bp+"/") {
				http.Redirect(w, r, "/analytics/overview/", http.StatusFound)
				return
			}
		}

		if r.URL.Path == "/__rcp_status" {
			cur, slots, err := sm.pickSlot(r.Host, prefID, manualSticky)
			w.Header().Set("Content-Type", "application/json")
			if err != nil {
				w.WriteHeader(503)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": err.Error(), "slots": []any{}})
				return
			}
			pubSlots := make([]map[string]any, 0, len(slots))
			for _, s := range slots {
				pubSlots = append(pubSlots, map[string]any{"id": s.ID, "label": s.Label})
			}
			go sm.bindSessionSlot(sessionTokenFromRequest(r), cur)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"ok":            true,
				"current_id":    cur.ID,
				"current_label": cur.Label,
				"slots":         pubSlots,
			})
			return
		}

		if r.URL.Path == "/__rcp_report_logged_out" && r.Method == http.MethodPost {
			var body struct {
				Reason string `json:"reason"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			if prefID > 0 {
				rsn := strings.TrimSpace(body.Reason)
				if rsn == "" {
					rsn = "spa_guest_login_screen"
				}
				hops := rcpHopCount(r)
				if hops >= rcpHopMax {
					// Still mark cooldown, but do not keep switching/reloading (redirect/autoloop).
					_, _ = sm.failover(r.Host, prefID, "upstream_logged_out", rsn)
					clearRcpHop(w)
					log.Printf("[RCP] slot=%d SPA report hop-limited (%s) — cooldown only", prefID, rsn)
					_ = json.NewEncoder(w).Encode(map[string]any{"switched": false, "limited": true})
					return
				}
				log.Printf("[RCP] slot=%d reported SPA state (%s) -> cooldown", prefID, rsn)
				if next, ferr := sm.failover(r.Host, prefID, "upstream_logged_out", rsn); ferr == nil {
					bumpRcpHop(w, hops)
					clearStickyCookie(w)
					setSlotCookies(w, next.ID, false)
					go sm.bindSessionSlot(sessionTokenFromRequest(r), next)
					_ = json.NewEncoder(w).Encode(map[string]any{"switched": true, "slot_id": next.ID, "label": next.Label})
					return
				}
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"switched": false})
			return
		}

		if r.URL.Path == "/__rcp_switch" && r.Method == http.MethodPost {
			var body struct {
				SlotID int `json:"slot_id"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			w.Header().Set("Content-Type", "application/json")
			target, _, err := sm.pickSlot(r.Host, body.SlotID, true)
			if err != nil || target.ID != body.SlotID {
				// Requested slot is no longer usable; pick next healthy (auto — not a manual stick)
				next, _, nerr := sm.pickSlot(r.Host, 0, false)
				if nerr != nil {
					_ = json.NewEncoder(w).Encode(map[string]any{"switched": false, "error": "Account problem — no healthy server available"})
					return
				}
				clearStickyCookie(w)
				setSlotCookies(w, next.ID, false)
				go sm.bindSessionSlot(sessionTokenFromRequest(r), next)
				_ = json.NewEncoder(w).Encode(map[string]any{"switched": true, "slot_id": next.ID, "warning": "Account problem — switched to " + next.Label})
				return
			}
			// Quick live health check on target slot before switching
			probeReq, _ := http.NewRequest(http.MethodGet, strings.TrimRight(target.UpstreamURL, "/")+"/", nil)
			probeReq.Header.Set("Accept", "text/html")
			probeResp, perr := forwardToSlot(probeReq, nil, target)
			bad := perr != nil
			reason := ""
			targetHost := ""
			if tu, terr := url.Parse(target.UpstreamURL); terr == nil {
				targetHost = tu.Host
			}
			failKind := "provider_expired"
			if perr != nil {
				reason = perr.Error()
			} else {
				probeBody, _ := io.ReadAll(io.LimitReader(probeResp.Body, 256*1024))
				probeResp.Body.Close()
				// Markhor "One moment" / short proof pages are OK — sticky switch must not
				// bounce the user to Server 1. Document nav will mint mh_bp (or recover).
				if isMarkhorUpstream(target.UpstreamURL) && (isMarkhorOneMomentHTML(probeBody) || isMarkhorSignedOutHTML(probeBody) || isMarkhorSignedOutJSON(probeBody)) {
					bad = false
				} else if isMarkhorOneMomentHTML(probeBody) {
					bad = false
				} else if busy, bReason := isSemrushServerBusyHTML(probeBody); busy {
					// Maintenance / capacity — do not land the user on this server.
					log.Printf("[RCP] switch to slot=%d (%s) probe Semrush busy (%s) — reject", target.ID, target.Label, bReason)
					bad = true
					reason = bReason
					failKind = "upstream_logged_out"
				} else {
					bad, reason = isUpstreamAuthFailure(probeReq, targetHost, probeResp.StatusCode, probeResp.Header.Get("Location"))
					if !bad {
						bad, reason = isLoggedOutBody(probeBody)
					}
					if !bad {
						if guest, gReason := isSemrushLoggedOutHTML(probeBody); guest {
							bad = true
							reason = gReason
							failKind = "upstream_logged_out"
						}
					}
				}
			}
			if bad && isMarkhorUpstream(target.UpstreamURL) {
				// Keep the user's Markhor choice; recovery happens on the next page load.
				log.Printf("[RCP] switch to Markhor slot=%d (%s) probe soft-fail (%s) — sticking anyway", target.ID, target.Label, reason)
				bad = false
			}
			if bad {
				log.Printf("[RCP] switch rejected slot=%d (%s) kind=%s reason=%s -> failover", target.ID, target.Label, failKind, reason)
				next, ferr := sm.failover(r.Host, target.ID, failKind, "manual_switch_check:"+reason)
				if ferr != nil {
					_ = json.NewEncoder(w).Encode(map[string]any{"switched": false, "error": "Account problem on " + target.Label})
					return
				}
				clearStickyCookie(w)
				setSlotCookies(w, next.ID, false)
				go sm.bindSessionSlot(sessionTokenFromRequest(r), next)
				_ = json.NewEncoder(w).Encode(map[string]any{"switched": true, "slot_id": next.ID, "warning": "Account problem on " + target.Label + " — switched to " + next.Label})
				return
			}
			log.Printf("[RCP] switch ok slot=%d (%s)", target.ID, target.Label)
			setSlotCookies(w, target.ID, true)
			go sm.bindSessionSlot(sessionTokenFromRequest(r), target)
			_ = json.NewEncoder(w).Encode(map[string]any{"switched": true, "slot_id": target.ID, "label": target.Label})
			return
		}

		var bodyBytes []byte
		if r.Body != nil {
			bodyBytes, _ = io.ReadAll(io.LimitReader(r.Body, 10<<20))
			r.Body.Close()
		}

		// Shared JS/CSS/font/image disk cache — keyed by path only (not slot), so
		// adding/removing pool websites does not bust assets other servers already warmed.
		servedStatic, staticKey, staticLeader := tryServeStaticCache(w, r)
		if servedStatic {
			return
		}
		if staticLeader {
			defer completeStaticFlight(staticKey)
		}

		var resp *http.Response
		var slot poolSlot
		var slotErr error
		slot, _, slotErr = sm.pickSlot(r.Host, prefID, manualSticky)
		if slotErr != nil {
			writeSimplePage(w, http.StatusServiceUnavailable, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
			return
		}
		if su, serr := url.Parse(slot.UpstreamURL); serr == nil {
			if mapped := remapCDNPathForSlot(r.URL.Path, su.Host); mapped != r.URL.Path {
				r.URL.Path = mapped
				r.URL.RawPath = ""
			}
		}
		for attempt := 0; attempt < 6; attempt++ {
			slotHost := ""
			if su, serr := url.Parse(slot.UpstreamURL); serr == nil {
				slotHost = su.Host
			}
			var err error
			resp, err = forwardToSlot(r, bodyBytes, slot)
			if err != nil && errors.Is(err, context.Canceled) {
				return
			}
			needFailover := err != nil
			failReason := ""
			if err != nil {
				failReason = err.Error()
			} else if bad, rsn := isUpstreamAuthFailure(r, slotHost, resp.StatusCode, resp.Header.Get("Location")); bad {
				// Markhor often returns 401/403 JSON during bot-proof — try mh_bp refresh before failover.
				if isMarkhorUpstream(slot.UpstreamURL) && isDocumentNav(r) && (resp.StatusCode == 401 || resp.StatusCode == 403) {
					probeBody, _ := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
					resp.Body.Close()
					rememberMarkhorSlotCookie(slot.ID, absorbMarkhorSetCookies(markhorSlotCookie(slot), resp.Header))
					if isMarkhorSignedOutJSON(probeBody) || len(probeBody) < 64 {
						log.Printf("[RCP] slot=%d (%s) Markhor %d — refreshing mh_bp then retry", slot.ID, slot.Label, resp.StatusCode)
						refreshMarkhorProof(r.Context(), r, slot)
						resp, err = forwardToSlot(r, bodyBytes, slot)
						if err != nil {
							needFailover = true
							failReason = err.Error()
							resp = nil
						} else if bad2, rsn2 := isUpstreamAuthFailure(r, slotHost, resp.StatusCode, resp.Header.Get("Location")); bad2 {
							resp.Body.Close()
							resp = nil
							needFailover = true
							failReason = rsn2
						}
					} else {
						needFailover = true
						failReason = rsn
						resp = nil
					}
				} else if isDocumentNav(r) && (resp.StatusCode == http.StatusBadGateway || resp.StatusCode == http.StatusServiceUnavailable) {
					// Maintenance / capacity pages sometimes arrive as 502/503 with HTML body.
					// Peek before treating as provider_expired → down.
					probeBody, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
					resp.Body.Close()
					if busy, busyReason := isSemrushServerBusyHTML(probeBody); busy {
						log.Printf("[RCP] slot=%d (%s) Semrush server busy via HTTP %d (%s) -> cooldown (no automation)", slot.ID, slot.Label, resp.StatusCode, busyReason)
						if next, ferr := sm.failover(r.Host, slot.ID, "upstream_logged_out", busyReason); ferr == nil {
							clearStickyCookie(w)
							manualSticky = false
							slot = next
							continue
						}
						writeSimplePage(w, http.StatusServiceUnavailable, "Server Busy", "Please try with another server — switching…")
						return
					}
					resp = nil
					needFailover = true
					failReason = rsn
				} else {
					resp.Body.Close()
					resp = nil
					needFailover = true
					failReason = rsn
				}
			}
			if !needFailover {
				break
			}
			log.Printf("[RCP] attempt=%d slot=%d (%s) failed reason=%s -> auto-failover", attempt+1, slot.ID, slot.Label, failReason)
			next, ferr := sm.failover(r.Host, slot.ID, "provider_expired", failReason)
			if ferr != nil {
				writeSimplePage(w, http.StatusServiceUnavailable, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
				return
			}
			clearStickyCookie(w)
			manualSticky = false
			slot = next
		}
		if resp == nil {
			writeSimplePage(w, http.StatusServiceUnavailable, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
			return
		}
		defer resp.Body.Close()

		// Persist slot cookie (manual sticky only if user already chose via switcher)
		if prefID != slot.ID {
			setSlotCookies(w, slot.ID, manualSticky)
		}
		go sm.bindSessionSlot(sessionTokenFromRequest(r), slot)

		publicOrigin := publicOriginEarly
		upBase := strings.TrimRight(slot.UpstreamURL, "/")
		upHost := ""
		if pu, perr := url.Parse(upBase); perr == nil {
			upHost = pu.Host
		}

		// ABSOLUTE REDIRECT JAIL: never allow any 3xx Location pointing to an external host to reach the browser!
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			if rawLoc := strings.TrimSpace(resp.Header.Get("Location")); rawLoc != "" {
				rewrittenLoc := rewriteUpstreamText(rawLoc, upBase, upHost, publicOrigin, r.Host)
				if lu, lerr := url.Parse(rewrittenLoc); lerr == nil && lu.Host != "" && !strings.EqualFold(lu.Host, r.Host) {
					log.Printf("[RCP] BLOCKED external redirect slot=%d (%s) loc=%s", slot.ID, slot.Label, rawLoc)
					_, _ = sm.failover(r.Host, slot.ID, "provider_expired", "blocked_external_redirect:"+lu.Host)
					writeSimplePage(w, http.StatusServiceUnavailable, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
					return
				}
			}
		}

		for k, vals := range resp.Header {
			lk := strings.ToLower(k)
			if lk == "set-cookie" || lk == "content-length" || lk == "content-security-policy" || lk == "strict-transport-security" || lk == "x-frame-options" || lk == "cache-control" || lk == "pragma" || lk == "expires" ||
				strings.HasPrefix(lk, "access-control-") {
				continue
			}
			for _, v := range vals {
				if lk == "location" {
					v = rewriteUpstreamText(v, upBase, upHost, publicOrigin, r.Host)
				}
				w.Header().Add(k, v)
			}
		}
		setProxyCorsHeaders(w, r)
		w.Header().Set("X-Recloud-Pool-Slot", slot.Label)
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		setStaticBrowserCacheHeaders(w, r.URL.Path, ct)
		if strings.Contains(ct, "text/html") || strings.Contains(ct, "text/plain") {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Del("X-Proxy-Cache")
			rawHTML, _ := io.ReadAll(resp.Body)
			if isDocumentNav(r) {
				if isMarkhorUpstream(slot.UpstreamURL) {
					rememberMarkhorSlotCookie(slot.ID, absorbMarkhorSetCookies(markhorSlotCookie(slot), resp.Header))
				}
				// Markhor One moment: keep existing mh_bp (re-enroll of same login is one-shot
				// and returns out:1). Only mint proof when memory has none; otherwise recover
				// with a forced fresh login. Passing One moment to the browser → signed out.
				if isMarkhorUpstream(slot.UpstreamURL) && (isMarkhorOneMomentHTML(rawHTML) || isMarkhorSignedOutHTML(rawHTML) || isMarkhorSignedOutJSON(rawHTML)) {
					hadProof := markhorCookieHeaderHas(markhorSlotCookie(slot), "mh_bp")
					if hadProof && isMarkhorOneMomentHTML(rawHTML) {
						log.Printf("[RCP] slot=%d (%s) Markhor one-moment with mh_bp — retry without re-enroll", slot.ID, slot.Label)
						if retryResp, rerr := forwardToSlot(r, bodyBytes, slot); rerr == nil && retryResp != nil {
							raw2, _ := io.ReadAll(retryResp.Body)
							retryResp.Body.Close()
							rememberMarkhorSlotCookie(slot.ID, absorbMarkhorSetCookies(markhorSlotCookie(slot), retryResp.Header))
							rawHTML = raw2
							resp = retryResp
						}
					} else if !hadProof && isMarkhorOneMomentHTML(rawHTML) {
						log.Printf("[RCP] slot=%d (%s) Markhor one-moment — first enroll attempt", slot.ID, slot.Label)
						jar := refreshMarkhorProof(r.Context(), r, slot)
						if markhorCookieHeaderHas(jar, "mh_bp") {
							if retryResp, rerr := forwardToSlot(r, bodyBytes, slot); rerr == nil && retryResp != nil {
								raw2, _ := io.ReadAll(retryResp.Body)
								retryResp.Body.Close()
								rememberMarkhorSlotCookie(slot.ID, absorbMarkhorSetCookies(markhorSlotCookie(slot), retryResp.Header))
								rawHTML = raw2
								resp = retryResp
							}
						}
					}
					if isMarkhorOneMomentHTML(rawHTML) || isMarkhorSignedOutHTML(rawHTML) || isMarkhorSignedOutJSON(rawHTML) {
						log.Printf("[RCP] slot=%d (%s) Markhor still blocked — force re-login then enroll", slot.ID, slot.Label)
						if fresh, retryResp, raw2, ok := sm.recoverMarkhorPreferredSlot(r.Context(), r, r.Host, slot, bodyBytes); ok {
							slot = fresh
							rawHTML = raw2
							resp = retryResp
							setSlotCookies(w, slot.ID, manualSticky)
							go sm.bindSessionSlot(sessionTokenFromRequest(r), slot)
						} else if next, ferr := sm.failover(r.Host, slot.ID, "provider_expired", "markhor_recover_failed"); ferr == nil {
							go sm.bindSessionSlot(sessionTokenFromRequest(r), next)
							redirectToSlotOrStop(w, r, next, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
							return
						} else {
							clearRcpHop(w)
							writeSimplePage(w, http.StatusServiceUnavailable, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
							return
						}
					}
				}
				if isMarkhorOneMomentHTML(rawHTML) {
					// Last resort pass-through (should be rare after recover).
					log.Printf("[RCP] slot=%d (%s) Markhor one-moment — pass through bare", slot.ID, slot.Label)
					w.WriteHeader(resp.StatusCode)
					_, _ = w.Write(rawHTML)
					return
				} else if busy, busyReason := isSemrushServerBusyHTML(rawHTML); busy {
					// Maintenance / capacity — cooldown + hop-capped switch (never endless 302).
					log.Printf("[RCP] slot=%d (%s) Semrush server busy (%s) -> cooldown (no automation)", slot.ID, slot.Label, busyReason)
					if next, ferr := sm.failover(r.Host, slot.ID, "upstream_logged_out", busyReason); ferr == nil {
						go sm.bindSessionSlot(sessionTokenFromRequest(r), next)
						redirectToSlotOrStop(w, r, next, "Server Busy", "All nearby servers are under maintenance — pick another from the Server menu, or try again shortly.")
						return
					}
					clearRcpHop(w)
					writeSimplePage(w, http.StatusServiceUnavailable, "Server Busy", "Please try with another server — switching…")
					return
				} else if badBody, bReason := isLoggedOutBody(rawHTML); badBody {
					log.Printf("[RCP] slot=%d (%s) provider session expired (%s) -> auto-failover", slot.ID, slot.Label, bReason)
					if next, ferr := sm.failover(r.Host, slot.ID, "provider_expired", bReason); ferr == nil {
						go sm.bindSessionSlot(sessionTokenFromRequest(r), next)
						redirectToSlotOrStop(w, r, next, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
						return
					}
					clearRcpHop(w)
					writeSimplePage(w, http.StatusServiceUnavailable, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
					return
				} else if guest, gReason := isSemrushLoggedOutHTML(rawHTML); guest {
					log.Printf("[RCP] slot=%d (%s) upstream Semrush logged out (%s) -> cooldown (no automation)", slot.ID, slot.Label, gReason)
					if next, ferr := sm.failover(r.Host, slot.ID, "upstream_logged_out", gReason); ferr == nil {
						go sm.bindSessionSlot(sessionTokenFromRequest(r), next)
						redirectToSlotOrStop(w, r, next, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
						return
					}
					clearRcpHop(w)
					writeSimplePage(w, http.StatusServiceUnavailable, "Cookie Problem", "Contact to Admin/Provider to fix it ASAP")
					return
				}
				clearRcpHop(w)
			}
			rewritten := rewriteUpstreamText(string(rawHTML), upBase, upHost, publicOrigin, r.Host)
			if strings.Contains(ct, "text/html") {
				sp := cdnPrefixForUpstream(upHost)
				cp := "/cdn-proxy"
				if sp == "/__sproxy__" {
					cp = "/__cproxy__"
				}
				rewritten = injectCDNRewriteHead(rewritten, sp, cp)
				rewritten = injectSwitcherOverlay(rewritten)
				rewritten = injectSecurityOverlay(rewritten)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.WriteString(w, rewritten)
			return
		}
		if strings.Contains(ct, "javascript") || strings.Contains(ct, "text/css") || strings.Contains(ct, "application/json") {
			rawBody, _ := io.ReadAll(resp.Body)
			if strings.Contains(ct, "application/json") {
				w.Header().Set("Cache-Control", "no-store")
				w.Header().Del("X-Proxy-Cache")
			}
			rewritten := rewriteUpstreamText(string(rawBody), upBase, upHost, publicOrigin, r.Host)
			out := []byte(rewritten)
			if staticKey != "" && !strings.Contains(ct, "application/json") {
				storeStaticCache(staticKey, resp.StatusCode, resp.Header.Get("Content-Type"), out)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(out)
			return
		}
		if staticKey != "" && isStaticCacheablePath(r.URL.Path) {
			rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, staticCacheMax+1))
			if len(rawBody) <= staticCacheMax {
				storeStaticCache(staticKey, resp.StatusCode, resp.Header.Get("Content-Type"), rawBody)
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = w.Write(rawBody)
			return
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})

	log.Printf("recloud-pool-proxy listening on http://%s (panel=%s website_id=%s access_gate=%v)", addr, panelURL, defWid, gateEnabled)
	log.Fatal(http.ListenAndServe(addr, handler))
}
