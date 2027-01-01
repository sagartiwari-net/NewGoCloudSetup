package main

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"crypto/tls"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

//go:embed export-tool.js
var embeddedExportToolJS string

type poolSlot struct {
	ID         int    `json:"id"`
	SourceType string `json:"source_type"`
	Label      string `json:"label"`
	Cookie     string `json:"cookie"`
	Proxy      string `json:"proxy"`
	ShowLimit  bool   `json:"show_limit"`
	Status     string `json:"status"`
}

type slotRuntime struct {
	slot        poolSlot
	ssoJWT      string
	deviceFP    string
	activatedAt time.Time
	inFlight    int64
	totalHits   int64
	downUntil   time.Time
	proxyFailed bool // the last failure was the account's own proxy
}

const upstreamFixedUA = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36"

func computeDeviceFP(cookieStr string) string {
	tok := extractCookieValue(cookieStr, "sso_token")
	if tok == "" {
		tok = extractCookieValue(cookieStr, "SSO-JWT")
	}
	if tok == "" {
		tok = cookieStr
	}
	sum := sha256.Sum256([]byte(upstreamFixedUA + "|" + tok))
	return hex.EncodeToString(sum[:16])
}

func activateSlotSession(st *siteState, rt *slotRuntime) bool {
	if rt == nil || rt.deviceFP == "" {
		return false
	}
	body := fmt.Sprintf(`{"user-agent-hash":"%s"}`, rt.deviceFP)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://www.semrush.com/sso/user-sessions/activate", bytes.NewReader([]byte(body)))
	if err != nil {
		return false
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Origin", "https://www.semrush.com")
	req.Header.Set("Referer", "https://www.semrush.com/")
	req.Header.Set("Custom-User-Hash", rt.deviceFP)
	req.Header.Set("Cookie", rt.slot.Cookie)
	req.Header.Set("User-Agent", upstreamFixedUA)

	client := &http.Client{Transport: getTransport(rt.slot.Proxy)}
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, resp.Body)
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusNoContent {
		if st != nil {
			st.setActivated(rt)
		} else {
			rt.activatedAt = time.Now()
		}
		log.Printf("[SMO] ✅ activated slot=%d (status=%d)", rt.slot.ID, resp.StatusCode)
		return true
	}
	log.Printf("[SMO] ⚠️ activate slot=%d status=%d", rt.slot.ID, resp.StatusCode)
	return false
}

var (
	hub *poolHub

	panelAPIURL    string
	panelAPISecret string
	listenAddr     string
	gate           *accessGate

	transportMu sync.RWMutex
	transports  = map[string]*http.Transport{}

	failoverSentMu sync.Mutex
	failoverSentAt = map[int]time.Time{}
)

func envOr(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func extractCookieValue(cookieHeader, name string) string {
	for _, part := range strings.Split(cookieHeader, ";") {
		p := strings.TrimSpace(part)
		if p == "" {
			continue
		}
		eq := strings.IndexByte(p, '=')
		if eq <= 0 {
			continue
		}
		if strings.TrimSpace(p[:eq]) == name {
			return strings.TrimSpace(p[eq+1:])
		}
	}
	return ""
}

func getTransport(proxyStr string) *http.Transport {
	key := strings.TrimSpace(proxyStr)
	transportMu.RLock()
	tr, ok := transports[key]
	transportMu.RUnlock()
	if ok {
		return tr
	}
	transportMu.Lock()
	defer transportMu.Unlock()
	if tr, ok := transports[key]; ok {
		return tr
	}
	tr = &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: false},
		DialContext: (&net.Dialer{
			Timeout:   15 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		MaxIdleConns:          200,
		MaxIdleConnsPerHost:   64,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   12 * time.Second,
		ResponseHeaderTimeout: 35 * time.Second,
		DisableCompression:    true,
	}
	if key != "" {
		if !strings.Contains(key, "://") {
			key = "http://" + key
		}
		if u, err := url.Parse(key); err == nil {
			tr.Proxy = http.ProxyURL(u)
		}
	}
	transports[strings.TrimSpace(proxyStr)] = tr
	return tr
}

func sanitizeSlotCookie(raw string) string {
	s := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if s == "" {
		return ""
	}
	clean := func(v string) string {
		r := strings.NewReplacer("\r", "", "\n", "", "\x00", "", "\t", " ")
		return strings.TrimSpace(r.Replace(v))
	}
	parseArr := func(rawJSON []byte) string {
		var arr []struct {
			Name   string `json:"name"`
			Value  any    `json:"value"`
			Domain string `json:"domain"`
		}
		if json.Unmarshal(rawJSON, &arr) != nil || len(arr) == 0 {
			return ""
		}
		parts := make([]string, 0, len(arr))
		for _, c := range arr {
			name := clean(c.Name)
			if name == "" {
				continue
			}
			dom := strings.ToLower(clean(c.Domain))
			if dom != "" && !strings.Contains(dom, "semrush.com") {
				continue
			}
			val := ""
			if c.Value != nil {
				val = clean(fmt.Sprint(c.Value))
			}
			parts = append(parts, name+"="+val)
		}
		return strings.Join(parts, "; ")
	}
	if strings.HasPrefix(s, "[") {
		if out := parseArr([]byte(s)); out != "" {
			return out
		}
	}
	if strings.HasPrefix(s, "{") {
		var obj map[string]json.RawMessage
		if json.Unmarshal([]byte(s), &obj) == nil {
			for _, k := range []string{"cookies", "Cookies", "data"} {
				if rawArr, ok := obj[k]; ok {
					if out := parseArr(rawArr); out != "" {
						return out
					}
				}
			}
		}
	}
	if len(s) > 7 && strings.EqualFold(s[:7], "cookie:") {
		s = strings.TrimSpace(s[7:])
	}
	return clean(s)
}

func notifyPanelFailover(websiteID int, rt *slotRuntime, reason, panelUser, panelIP string) {
	if rt == nil || websiteID <= 0 {
		return
	}
	failoverSentMu.Lock()
	if prev, ok := failoverSentAt[rt.slot.ID]; ok && time.Since(prev) < 25*time.Second {
		failoverSentMu.Unlock()
		return
	}
	failoverSentAt[rt.slot.ID] = time.Now()
	failoverSentMu.Unlock()

	go func(wid, id int, src, why, user, ip string) {
		body, _ := json.Marshal(map[string]any{
			"website_id":  wid,
			"slot_id":     id,
			"source_type": src,
			"reason":      why,
			"username":    user,
			"client_ip":   ip,
		})
		endpoint := fmt.Sprintf("%s/api/internal/semrush-official-pool/failover", strings.TrimRight(panelAPIURL, "/"))
		ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
		defer cancel()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return
		}
		req.Header.Set("Content-Type", "application/json")
		if panelAPISecret != "" {
			req.Header.Set("X-Panel-Secret", panelAPISecret)
		}
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			resp.Body.Close()
		}
		log.Printf("[SMO] reported failover wid=%d slot=%d source=%s reason=%s", wid, id, src, why)
	}(websiteID, rt.slot.ID, rt.slot.SourceType, reason, panelUser, panelIP)
}

func isLoggedOutRedirect(loc string) (bool, string) {
	l := strings.ToLower(strings.TrimSpace(loc))
	if l == "" {
		return false, ""
	}
	if strings.Contains(l, "/login") || strings.Contains(l, "/signup") || strings.Contains(l, "/sso/") || strings.Contains(l, "/auth/login") || strings.Contains(l, "accounts.google.com") {
		return true, "redirect_login:" + l
	}
	if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") {
		if u, err := url.Parse(l); err == nil {
			h := strings.ToLower(u.Hostname())
			if h != "" && !strings.HasSuffix(h, "semrush.com") {
				return true, "redirect_external:" + h
			}
		}
	}
	return false, ""
}

func isHourlyReportLimitBody(body []byte) bool {
	sample := body
	if len(sample) > 256*1024 {
		sample = sample[:256*1024]
	}
	s := strings.ToLower(string(sample))
	return strings.Contains(s, "reached your report limit for this hour") ||
		strings.Contains(s, "report limit for this hour")
}

func isJSI18nPath(reqPath string) bool {
	p := strings.ToLower(strings.TrimSpace(reqPath))
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	return p == "/jsi18n" || strings.HasPrefix(p, "/jsi18n/")
}

func isScriptAssetPath(reqPath string) bool {
	p := strings.ToLower(strings.TrimSpace(reqPath))
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	if isJSI18nPath(p) {
		return true
	}
	if strings.HasPrefix(p, "/__static__/") || strings.HasPrefix(p, "/site/static/") {
		return true
	}
	return strings.HasSuffix(p, ".js") || strings.HasSuffix(p, ".css") || strings.HasSuffix(p, ".map")
}

// isI18nAssetPath: translation files (e.g. /on-page-seo-checker/locales/en/translation.json) hold the wording of
// the login and sign-up screens too, so their text says nothing about the session.
func isI18nAssetPath(reqPath string) bool {
	p := strings.ToLower(strings.TrimSpace(reqPath))
	if i := strings.IndexByte(p, '?'); i >= 0 {
		p = p[:i]
	}
	return strings.Contains(p, "/locales/") || strings.Contains(p, "/i18n/") || strings.HasSuffix(p, "translation.json")
}

func isLoggedOutBody(status int, reqPath string, contentType string, body []byte) (bool, string) {
	lowerPath := strings.ToLower(reqPath)
	if status == 401 && (strings.HasPrefix(lowerPath, "/seo/api/") || strings.HasPrefix(lowerPath, "/dpa/")) {
		return true, "api_401"
	}
	// Script and static files are not session pages. From the server, /jsi18n/
	// can return a 403 guest HTML document even while the slot cookie is valid.
	if isScriptAssetPath(lowerPath) || isI18nAssetPath(lowerPath) {
		return false, ""
	}
	// An error page (not found, server error) shows the guest header whoever asks; it is not a logout.
	if status == 404 || status == 410 || status >= 500 {
		return false, ""
	}
	ct := strings.ToLower(contentType)
	if !strings.Contains(ct, "text/html") && !strings.Contains(ct, "application/json") {
		return false, ""
	}
	// Inspect up to 256KB for guest markers
	sample := body
	if len(sample) > 256*1024 {
		sample = sample[:256*1024]
	}
	s := string(sample)
	if isHourlyReportLimitBody(sample) {
		return true, "hourly_report_limit"
	}
	if strings.Contains(s, `"user_type", "unlogged"`) || strings.Contains(s, `"user_type","unlogged"`) ||
		strings.Contains(s, `"usertype": "unlogged"`) || strings.Contains(s, `"usertype":"unlogged"`) ||
		strings.Contains(s, `"user_type": "unlogged"`) || strings.Contains(s, `"user_type":"unlogged"`) {
		return true, "unlogged_analytics_marker"
	}
	if strings.Contains(s, "Don't have a Semrush account?") || strings.Contains(s, "Don&#39;t have a Semrush account?") {
		return true, "login_page_marker"
	}
	if strings.Contains(s, "Already registered?") && strings.Contains(s, "Log in") {
		return true, "signup_page_marker"
	}
	if strings.Contains(s, "Sign in with Google") && strings.Contains(s, "Forgot your password?") {
		return true, "signin_form_marker"
	}
	if strings.Contains(s, ">Start for free<") && strings.Contains(s, ">Log In<") {
		return true, "guest_header_marker"
	}
	return false, ""
}

func resolveUpstreamTarget(path string) (host string, rewrittenPath string, isCDN bool) {
	switch {
	case strings.HasPrefix(path, "/static-proxy/") || path == "/static-proxy":
		return "static.semrush.com", "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/static-proxy"), "/"), true
	case strings.HasPrefix(path, "/secure-proxy/") || path == "/secure-proxy":
		return "secure.semrush.com", "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/secure-proxy"), "/"), true
	case strings.HasPrefix(path, "/cdn-proxy/") || path == "/cdn-proxy":
		return "cdn.semrush.com", "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/cdn-proxy"), "/"), true
	case strings.HasPrefix(path, "/ai-proxy/") || path == "/ai-proxy":
		return "ai-visibility-index.semrush.com", "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/ai-proxy"), "/"), true
	default:
		return "www.semrush.com", path, false
	}
}

func proxyOriginFor(r *http.Request) (scheme, host, origin string) {
	scheme = "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host = r.Host
	if xf := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xf != "" {
		host = strings.Split(xf, ",")[0]
	}
	return scheme, host, scheme + "://" + host
}

const cdnRewriteVersion = "20261219b"

var (
	cdnAssetPlain   = regexp.MustCompile(`(?i)((?:(?:https?:)?//[^"'\\\s]+)?/(?:static-proxy|secure-proxy|cdn-proxy|ai-proxy)/[^"'\\\s]+\.(?:js|mjs|css)(?:\?[^"'\\\s]*)?)([^A-Za-z0-9_]|$)`)
	cdnAssetEscaped = regexp.MustCompile(`(?i)(\\/(?:static-proxy|secure-proxy|cdn-proxy|ai-proxy)\\/(?:[^"'\\\s?]|\\/)+?\.(?:js|mjs|css)(?:\?[^"'\\\s]*)?)([^A-Za-z0-9_]|$)`)
)

func appendCDNCacheBuster(assetURL string) string {
	if strings.Contains(assetURL, "smv=") {
		return assetURL
	}
	if strings.Contains(assetURL, "?") {
		return assetURL + "&smv=" + cdnRewriteVersion
	}
	return assetURL + "?smv=" + cdnRewriteVersion
}

func bustCDNAssetMatch(re *regexp.Regexp, bodyStr string) string {
	return re.ReplaceAllStringFunc(bodyStr, func(match string) string {
		parts := re.FindStringSubmatch(match)
		if len(parts) < 3 {
			return match
		}
		return appendCDNCacheBuster(parts[1]) + parts[2]
	})
}

func bustCDNAssetURLs(bodyStr string) string {
	bodyStr = bustCDNAssetMatch(cdnAssetPlain, bodyStr)
	return bustCDNAssetMatch(cdnAssetEscaped, bodyStr)
}

func rewriteProxiedBody(bodyStr, proxyHost, proxyOrigin string) string {
	return bustCDNAssetURLs(rewriteBodyStrings(bodyStr, proxyHost, proxyOrigin))
}

func cdnBrowserCacheControl() string {
	return "private, no-cache, must-revalidate"
}

func upstreamQuery(raw string, isCDN bool) string {
	if !isCDN || raw == "" {
		return raw
	}
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	vals.Del("smv")
	return vals.Encode()
}

func rewriteBodyStrings(bodyStr, proxyHost, proxyOrigin string) string {
	repl := strings.NewReplacer(
		"https://www.semrush.com", proxyOrigin,
		"http://www.semrush.com", proxyOrigin,
		"//www.semrush.com", "//"+proxyHost,
		`\/www.semrush.com\/`, `\/`+proxyHost+`\/`,
		"https://static.semrush.com", proxyOrigin+"/static-proxy",
		"http://static.semrush.com", proxyOrigin+"/static-proxy",
		"//static.semrush.com", "//"+proxyHost+"/static-proxy",
		`\/static.semrush.com\/`, `\/`+proxyHost+`\/static-proxy\/`,
		"https://secure.semrush.com", proxyOrigin+"/secure-proxy",
		"http://secure.semrush.com", proxyOrigin+"/secure-proxy",
		"//secure.semrush.com", "//"+proxyHost+"/secure-proxy",
		`\/secure.semrush.com\/`, `\/`+proxyHost+`\/secure-proxy\/`,
		"https://cdn.semrush.com", proxyOrigin+"/cdn-proxy",
		"http://cdn.semrush.com", proxyOrigin+"/cdn-proxy",
		"//cdn.semrush.com", "//"+proxyHost+"/cdn-proxy",
		`\/cdn.semrush.com\/`, `\/`+proxyHost+`\/cdn-proxy\/`,
		"https://ai-visibility-index.semrush.com", proxyOrigin+"/ai-proxy",
		"http://ai-visibility-index.semrush.com", proxyOrigin+"/ai-proxy",
		"//ai-visibility-index.semrush.com", "//"+proxyHost+"/ai-proxy",
		`\/ai-visibility-index.semrush.com\/`, `\/`+proxyHost+`\/ai-proxy\/`,
	)
	return repl.Replace(bodyStr)
}

func buildInjectedScripts(proxyHost, proxyOrigin string) string {
	// Zero-cookie-leak client rewrite + DOM deletion (NOT just display:none) + dynamic top-right Server Switcher + embedded custom export-tool.js
	antiFlashCSS := `<style id="__smo_clean_css">
.ch2,.ch2-container,#ch2-dialog,[data-region="c1"],#ch2-dialog-title,#ch2-dialog-description,#onetrust-banner-sdk,.ot-sdk-container,div.snav-header__end,#raspr-hm-root-button,button.help-menu__button,[data-test="header-menu__user"],#srf-header-user-menu{display:none!important;visibility:hidden!important;pointer-events:none!important;}
</style>`
	switcherAndRewrite := antiFlashCSS + `<script>(function(){
if(window.__SMO_INIT__)return;window.__SMO_INIT__=true;
var ORIGIN=` + strconv.Quote(proxyOrigin) + `,HOST=` + strconv.Quote(proxyHost) + `;
function rw(u){
  if(typeof u!=="string")return u;
  u = u
    .replace(/^https?:\/\/www\.semrush\.com/i,ORIGIN)
    .replace(/^\/\/www\.semrush\.com/i,"//"+HOST)
    .replace(/^https?:\/\/static\.semrush\.com/i,ORIGIN+"/static-proxy")
    .replace(/^\/\/static\.semrush\.com/i,"//"+HOST+"/static-proxy")
    .replace(/^https?:\/\/secure\.semrush\.com/i,ORIGIN+"/secure-proxy")
    .replace(/^\/\/secure\.semrush\.com/i,"//"+HOST+"/secure-proxy")
    .replace(/^https?:\/\/cdn\.semrush\.com/i,ORIGIN+"/cdn-proxy")
    .replace(/^\/\/cdn\.semrush\.com/i,"//"+HOST+"/cdn-proxy")
    .replace(/^https?:\/\/ai-visibility-index\.semrush\.com/i,ORIGIN+"/ai-proxy")
    .replace(/^\/\/ai-visibility-index\.semrush\.com/i,"//"+HOST+"/ai-proxy");
  if(/\/(?:static|secure|cdn|ai)-proxy\//.test(u) && /\.(?:js|mjs|css)(?:$|\?)/.test(u) && !/[?&]smv=/.test(u)){
    u += (u.indexOf("?")>=0?"&":"?")+"smv=` + cdnRewriteVersion + `";
  }
  return u;
}
var origFetch=window.fetch;
if(origFetch){
  window.fetch=function(input,init){
    if(typeof input==="string")input=rw(input);
    else if(input&&typeof input.url==="string"){
      var nu=rw(input.url);
      if(nu!==input.url)input=new Request(nu,input);
    }
    return origFetch.call(this,input,init);
  };
}
var origOpen=XMLHttpRequest.prototype.open;
XMLHttpRequest.prototype.open=function(m,u){
  arguments[1]=rw(u);
  return origOpen.apply(this,arguments);
};
function isProtected(el){
  if(!el||!el.tagName)return true;
  if(el.tagName==="BODY"||el.tagName==="HTML"||el.id==="root"||el.id==="app"||el.id==="__smo_switcher"||el.id==="tm-limit-dock"||el.id==="semrush-export-container")return true;
  if(el.closest&&(el.closest("#__smo_switcher")||el.closest("#tm-limit-dock")||el.closest("#semrush-export-container")))return true;
  return false;
}
function purgeUnwantedDOM(){
  var sels=[
    "div.snav-header__end",
    "[data-test='header-menu__user']",
    "#srf-header-user-menu",
    ".srf-header__menu-item--user",
    "a[href*='/accounts/profile']",
    "a[href*='/accounts/subscription-info']",
    "a[href*='/sso/logout']",
    "#raspr-hm-root-button",
    "button.help-menu__button",
    ".ch2",
    ".ch2-container",
    "#ch2-dialog",
    "[data-region='c1']",
    "#onetrust-banner-sdk",
    ".ot-sdk-container",
    "[id*='cookie-banner' i]",
    "[class*='cookie-banner' i]",
    "[id*='cookie-consent' i]",
    "[class*='cookie-consent' i]"
  ];
  for(var i=0;i<sels.length;i++){
    try{
      var list=document.querySelectorAll(sels[i]);
      for(var j=0;j<list.length;j++){
        if(!isProtected(list[j]))list[j].remove();
      }
    }catch(e){}
  }
  if(!document.body)return;
  try{
    var walk=document.createTreeWalker(document.body,NodeFilter.SHOW_TEXT,null,false);
    var n,toRemove=[];
    while((n=walk.nextNode())){
      var v=n.nodeValue||"";
      if(v.indexOf("We use cookies to run our website")!==-1||v.indexOf("Allow all cookies")!==-1){
        var p=n.parentElement,best=null;
        for(var k=0;k<7&&p&&!isProtected(p);k++){
          var st=window.getComputedStyle?window.getComputedStyle(p):null;
          best=p;
          if(st&&(st.position==="fixed"||st.position==="sticky"||p.getAttribute("role")==="dialog"||p.id==="ch2-dialog")){
            break;
          }
          p=p.parentElement;
        }
        if(best&&!isProtected(best))toRemove.push(best);
      }
    }
    for(var r=0;r<toRemove.length;r++){
      if(toRemove[r].parentNode)toRemove[r].remove();
    }
  }catch(e){}
}
function mountSwitcher(){
  purgeUnwantedDOM();
  if(document.getElementById("__smo_switcher"))return;
  var host=document.createElement("div");
  host.id="__smo_switcher";
  host.style.cssText="all:initial;position:fixed!important;top:10px!important;right:14px!important;z-index:2147483647!important;display:block!important;";
  var root=host.attachShadow?host.attachShadow({mode:"open"}):host;
  root.innerHTML='<style>:host{position:fixed!important;top:10px!important;right:14px!important;z-index:2147483647!important;display:block!important;font-family:-apple-system,BlinkMacSystemFont,Segoe UI,Roboto,sans-serif!important}.btn{display:flex;align-items:center;gap:6px;background:#111827;color:#f9fafb;border:1px solid #374151;border-radius:999px;padding:6px 12px;cursor:pointer;box-shadow:0 4px 14px rgba(0,0,0,.28);font-weight:600;font-size:12px}.dot{width:7px;height:7px;border-radius:50%;background:#10b981;display:inline-block}.menu{display:none;position:absolute;right:0;top:36px;min-width:170px;background:#111827;border:1px solid #374151;border-radius:10px;padding:4px;box-shadow:0 10px 28px rgba(0,0,0,.38)}.item{width:100%;display:flex;align-items:center;justify-content:space-between;gap:8px;background:transparent;color:#f9fafb;border:none;border-radius:6px;padding:7px 10px;cursor:pointer;text-align:left;font-size:12px}.item:hover{background:#1f2937}.item.cur{background:#1f2937}.row{display:flex;align-items:center;gap:8px}.hint{background:#fff;color:#111827;border:1px solid #d1d5db;border-radius:999px;padding:6px 12px;cursor:pointer;box-shadow:0 4px 14px rgba(0,0,0,.16);font-weight:600;font-size:12px;white-space:nowrap}.hint[hidden]{display:none}</style><div class="row"><span id="h" class="hint" hidden>Change Server 👉🏻</span><button id="b" class="btn"><span class="dot"></span><span id="l">Server</span><span style="opacity:.7">▾</span></button></div><div id="m" class="menu"></div>';
  (document.documentElement||document.body).appendChild(host);
  var btn=root.getElementById("b"),menu=root.getElementById("m"),lbl=root.getElementById("l"),hint=root.getElementById("h");
  btn.onclick=function(e){e.stopPropagation();menu.style.display=menu.style.display==="block"?"none":"block";};
  hint.onclick=btn.onclick;
  document.addEventListener("click",function(){menu.style.display="none";});
  function loadSlots(){
    origFetch("/__smo_slots",{credentials:"same-origin"}).then(function(r){return r.json();}).then(function(d){
      if(!d||!Array.isArray(d.slots))return;
      menu.innerHTML="";
      hint.hidden=d.slots.length<2;
      d.slots.forEach(function(s){
        if(s.current)lbl.textContent=s.name;
        var item=document.createElement("button");
        item.className="item"+(s.current?" cur":"");
        item.innerHTML='<span>'+s.name+'</span><span style="font-size:10px;color:'+(s.current?"#10b981":"#9ca3af")+';">'+(s.current?"Active":"Switch")+'</span>';
        item.onclick=function(ev){
          ev.stopPropagation();
          menu.style.display="none";
          origFetch("/__smo_switch?id="+encodeURIComponent(s.id),{method:"POST",credentials:"same-origin"}).then(function(){window.location.reload();});
        };
        menu.appendChild(item);
      });
    }).catch(function(){});
  }
  loadSlots();
}
try{
  var obs=new MutationObserver(function(){purgeUnwantedDOM();});
  obs.observe(document.documentElement,{childList:true,subtree:true});
}catch(e){}
setInterval(function(){purgeUnwantedDOM();mountSwitcher();},800);
if(document.readyState==="loading")document.addEventListener("DOMContentLoaded",mountSwitcher);
else mountSwitcher();
})();</script>`

	exportTag := ""
	if strings.TrimSpace(embeddedExportToolJS) != "" {
		exportTag = "\n<script>\n" + embeddedExportToolJS + "\n</script>"
	}
	return switcherAndRewrite + exportTag
}

func renderUnavailable503(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"><title>Refreshing Session…</title><style>*{box-sizing:border-box;margin:0;padding:0}body{min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;background:#eef3f8;color:#0f172a;font-family:system-ui,-apple-system,Segoe UI,sans-serif}.card{width:min(440px,100%);background:#fff;border-radius:28px;box-shadow:0 24px 60px rgba(15,23,42,.08);padding:48px 36px 36px;text-align:center}.ring{width:78px;height:78px;margin:0 auto 22px;border-radius:50%;background:conic-gradient(#3b82f6 0 90deg,#e7eef8 90deg 360deg);display:grid;place-items:center;animation:spin 1s linear infinite}.inner{width:64px;height:64px;border-radius:50%;background:#fff}@keyframes spin{to{transform:rotate(360deg)}}h1{font-size:26px;line-height:1.2;font-weight:800;letter-spacing:-.03em;margin-bottom:12px;color:#0f172a}.msg{color:#64748b;font-size:15px;line-height:1.55}.foot{margin-top:18px;color:#94a3b8;font-size:13px}</style><script>setTimeout(function(){location.reload();},4000);</script></head><body><div class="card"><div class="ring"><div class="inner"></div></div><h1>Refreshing Session</h1><p class="msg">All server slots are currently refreshing. This page will automatically reconnect in a few seconds.</p><p class="foot">Please wait a moment</p></div></body></html>`))
}

// renderProxyProblem tells the customer the truth when every account fails on its own
// proxy: waiting does not help, someone has to fix the proxy. It looks again every 30s.
func renderProxyProblem(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusServiceUnavailable)
	_, _ = w.Write([]byte(`<!DOCTYPE html><html lang="en"><head><meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0"><title>Proxy problem</title><style>*{box-sizing:border-box;margin:0;padding:0}body{min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;background:#eef3f8;color:#0f172a;font-family:system-ui,-apple-system,Segoe UI,sans-serif}.card{width:min(440px,100%);background:#fff;border-radius:28px;box-shadow:0 24px 60px rgba(15,23,42,.08);padding:48px 36px 36px;text-align:center}h1{font-size:26px;line-height:1.2;font-weight:800;letter-spacing:-.03em;margin-bottom:12px;color:#0f172a}.msg{color:#64748b;font-size:15px;line-height:1.55}.foot{margin-top:18px;color:#94a3b8;font-size:13px}</style><script>setTimeout(function(){location.reload();},30000);</script></head><body><div class="card"><h1>Proxy problem</h1><p class="msg">This tool cannot reach the site through its proxy. Please contact the admin or support team.</p><p class="foot">Nothing is wrong with your own account</p></div></body></html>`))
}

// renderNoSlot is shown when no account can take the request.
func renderNoSlot(w http.ResponseWriter, st *siteState) {
	if st.allProxiesFailed() {
		renderProxyProblem(w)
		return
	}
	renderUnavailable503(w)
}

func siteForRequest(r *http.Request) (*siteState, error) {
	host := r.Host
	if xf := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); xf != "" {
		host = strings.Split(xf, ",")[0]
	}
	return hub.forHost(host)
}

func handleSlotsJSON(w http.ResponseWriter, r *http.Request) {
	currentID := 0
	if c, err := r.Cookie("smo_slot"); err == nil {
		currentID, _ = strconv.Atoi(strings.TrimSpace(c.Value))
	}
	st, err := siteForRequest(r)
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if err != nil || st == nil {
		_ = json.NewEncoder(w).Encode(map[string]any{"slots": []any{}, "error": "website_not_found"})
		return
	}
	_ = json.NewEncoder(w).Encode(map[string]any{
		"website_id": st.websiteID,
		"slots":      st.publicSlots(currentID),
	})
}

func handleSwitchSlot(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("id")))
	st, err := siteForRequest(r)
	if err != nil || st == nil || !st.hasSlot(id) {
		http.Error(w, "slot not found", http.StatusNotFound)
		return
	}
	http.SetCookie(w, &http.Cookie{
		Name:     "smo_slot",
		Value:    strconv.Itoa(id),
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		MaxAge:   86400 * 7,
	})
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"ok":true}`))
}

func decodeCompressedBody(enc string, raw []byte) ([]byte, bool) {
	switch strings.ToLower(strings.TrimSpace(enc)) {
	case "gzip":
		gr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return raw, false
		}
		defer gr.Close()
		out, err := io.ReadAll(gr)
		if err != nil {
			return raw, false
		}
		return out, true
	case "deflate":
		fr := flate.NewReader(bytes.NewReader(raw))
		defer fr.Close()
		out, err := io.ReadAll(fr)
		if err != nil {
			return raw, false
		}
		return out, true
	default:
		return raw, true
	}
}

func handleProxy(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/__smo_health" {
		st, err := siteForRequest(r)
		n := 0
		wid := 0
		if err == nil && st != nil {
			n = st.slotCount()
			wid = st.websiteID
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": err == nil, "website_id": wid, "slots": n})
		return
	}
	if r.URL.Path == "/__smo_slots" {
		handleSlotsJSON(w, r)
		return
	}
	if r.URL.Path == "/__smo_switch" {
		handleSwitchSlot(w, r)
		return
	}
	if r.URL.Path == "/access" || strings.HasPrefix(r.URL.Path, "/access/") {
		gate.handleAccess(w, r)
		return
	}
	if r.URL.Path == "/__pro_bind" || r.URL.Path == "/__pro_device_bind" {
		gate.handleDeviceBind(w, r)
		return
	}
	if r.URL.Path == "/__pro_usage" || r.URL.Path == "/__pro_limits" {
		dayUsed, dayLim, minUsed, minLim, showLimit, valid := gate.getUsageSnapshot(r)
		// Respect per-slot show_limit (hides icon only — server-side limits ALWAYS stay enforced!)
		if c, err := r.Cookie("smo_slot"); err == nil {
			if sid, err := strconv.Atoi(strings.TrimSpace(c.Value)); err == nil {
				if st, serr := siteForRequest(r); serr == nil && st != nil {
					if sl, ok := st.showLimitForSlot(sid); ok {
						showLimit = sl
					}
				}
			}
		}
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

	// Enforce signed access session, device fingerprint binding, daily + per-minute limits & analytics
	if gate != nil && !gate.requireSession(w, r) {
		return
	}
	panelUser, panelIP := "", ""
	if gate != nil {
		panelUser, panelIP = gate.sessionIdentity(r)
	}

	// Host → website isolation: never serve another site's Semrush cookies.
	st, siteErr := siteForRequest(r)
	if siteErr != nil || st == nil {
		log.Printf("[SMO] reject host=%s: %v", r.Host, siteErr)
		renderUnavailable503(w)
		return
	}

	// Block sensitive account/profile/billing/logout paths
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
	}
	for _, bp := range blockedPaths {
		if reqPathLower == bp || strings.HasPrefix(reqPathLower, bp+"/") {
			http.Redirect(w, r, "/analytics/overview/", http.StatusFound)
			return
		}
	}

	// Intercept /multilogin/ directly: activate session on current slot and bounce back to destination
	if reqPathLower == "/multilogin" || strings.HasPrefix(reqPathLower, "/multilogin/") {
		preferredID := 0
		if c, err := r.Cookie("smo_slot"); err == nil {
			preferredID, _ = strconv.Atoi(strings.TrimSpace(c.Value))
		}
		if rt := st.pickSlot(preferredID, map[int]bool{}); rt != nil {
			if !activateSlotSession(st, rt) {
				st.markSlotDown(rt, "multilogin_page_activate_failed", panelUser, panelIP)
			}
		}
		dest := r.URL.Query().Get("redirect_to")
		if dest == "" || !strings.HasPrefix(dest, "/") || strings.HasPrefix(dest, "//") || strings.Contains(strings.ToLower(dest), "multilogin") {
			dest = "/analytics/overview/"
		}
		http.Redirect(w, r, dest, http.StatusFound)
		return
	}

	// 1) Serve static CDN assets from 72h disk cache before touching upstream!
	cdnKey := cdnCacheKey(r)
	isCDNLeader := false
	if cdnKey != "" {
		served, leader := serveCachedCDN(w, r)
		if served {
			return
		}
		isCDNLeader = leader
		if isCDNLeader {
			defer completeCDNFlight(cdnKey)
		}
	}

	// Read request body once so we can safely retry across slots on failover
	var reqBodyBytes []byte
	if r.Body != nil {
		reqBodyBytes, _ = io.ReadAll(io.LimitReader(r.Body, 16<<20))
		r.Body.Close()
	}

	preferredID := 0
	if c, err := r.Cookie("smo_slot"); err == nil {
		preferredID, _ = strconv.Atoi(strings.TrimSpace(c.Value))
	}

	upstreamHost, rewrittenPath, isCDN := resolveUpstreamTarget(r.URL.Path)
	_, proxyHost, proxyOrigin := proxyOriginFor(r)

	excluded := map[int]bool{}
	const maxAttempts = 6

	for attempt := 0; attempt < maxAttempts; attempt++ {
		rt := st.pickSlot(preferredID, excluded)
		if rt == nil {
			renderNoSlot(w, st)
			return
		}

		atomic.AddInt64(&rt.inFlight, 1)
		atomic.AddInt64(&rt.totalHits, 1)

		targetURL := "https://" + upstreamHost + rewrittenPath
		if q := upstreamQuery(r.URL.RawQuery, isCDN); q != "" {
			targetURL += "?" + q
		}

		upReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bytes.NewReader(reqBodyBytes))
		if err != nil {
			atomic.AddInt64(&rt.inFlight, -1)
			http.Error(w, "bad upstream request", http.StatusBadGateway)
			return
		}

		// Copy safe client headers (NEVER forward browser cookies or Cloudflare/Nginx proxy headers!)
		for k, vals := range r.Header {
			lk := strings.ToLower(k)
			if lk == "cookie" || lk == "host" || lk == "connection" || lk == "keep-alive" ||
				lk == "proxy-connection" || lk == "upgrade" || lk == "accept-encoding" || lk == "content-length" ||
				lk == "x-real-ip" || lk == "forwarded" || lk == "via" || lk == "true-client-ip" || lk == "cdn-loop" ||
				strings.HasPrefix(lk, "x-forwarded-") || strings.HasPrefix(lk, "cf-") || strings.HasPrefix(lk, "x-device-") {
				continue
			}
			for _, v := range vals {
				upReq.Header.Add(k, v)
			}
		}
		upReq.Host = upstreamHost
		upReq.Header.Set("Accept-Encoding", "gzip, deflate")
		if ref := upReq.Header.Get("Referer"); ref != "" {
			upReq.Header.Set("Referer", strings.ReplaceAll(ref, proxyOrigin, "https://www.semrush.com"))
		}
		if orig := upReq.Header.Get("Origin"); orig != "" {
			upReq.Header.Set("Origin", "https://www.semrush.com")
		}
		if isScriptAssetPath(rewrittenPath) {
			upReq.Header.Set("Accept", "*/*")
			upReq.Header.Set("Sec-Fetch-Dest", "script")
			upReq.Header.Set("Sec-Fetch-Mode", "no-cors")
			upReq.Header.Del("Sec-Fetch-User")
		}

		// Inject slot cookie + server-side SSO-JWT + Custom-User-Hash strictly on the server (ZERO cookie leak to browser!)
		// /jsi18n/ is a public translation script. Sending the slot session with it made Semrush
		// answer the server with a 403 guest HTML page, and that page was treated as logout.
		if !isCDN {
			upReq.Header.Set("User-Agent", upstreamFixedUA)
			if isJSI18nPath(rewrittenPath) {
				upReq.Header.Del("Cookie")
				upReq.Header.Del("auth-data-jwt")
				upReq.Header.Del("Custom-User-Hash")
				upReq.Header.Set("Accept", "*/*")
			} else {
				upReq.Header.Set("Custom-User-Hash", rt.deviceFP)
				upReq.Header.Set("Cookie", rt.slot.Cookie)
				if rt.ssoJWT != "" {
					if v := strings.TrimSpace(upReq.Header.Get("auth-data-jwt")); v == "" || v == "null" {
						upReq.Header.Set("auth-data-jwt", rt.ssoJWT)
					}
				}
				if st.needsActivate(rt) {
					activateSlotSession(st, rt)
				}
			}
		}

		client := &http.Client{
			Transport: getTransport(rt.slot.Proxy),
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}

		resp, err := client.Do(upReq)
		atomic.AddInt64(&rt.inFlight, -1)
		if err != nil {
			// If the browser/client canceled the request, NEVER penalize or failover the slot!
			if r.Context().Err() != nil || strings.Contains(err.Error(), "context canceled") {
				return
			}
			excluded[rt.slot.ID] = true
			if !isCDN {
				st.markSlotDown(rt, "network_error:"+err.Error(), panelUser, panelIP)
				st.setProxyFailed(rt, rt.slot.Proxy != "" && isProxyError(err))
			}
			continue
		}

		// Check 3xx redirect for multilogin / logout / external jail
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			loc := resp.Header.Get("Location")
			if !isCDN {
				if strings.Contains(strings.ToLower(loc), "/multilogin") {
					resp.Body.Close()
					if activateSlotSession(st, rt) {
						// Retry same slot once after activation
						continue
					}
					excluded[rt.slot.ID] = true
					st.markSlotDown(rt, "multilogin_activate_failed", panelUser, panelIP)
					continue
				}
				if bad, why := isLoggedOutRedirect(loc); bad {
					resp.Body.Close()
					excluded[rt.slot.ID] = true
					st.markSlotDown(rt, why, panelUser, panelIP)
					continue
				}
			}
		}

		rawBody, readErr := io.ReadAll(io.LimitReader(resp.Body, 25<<20))
		resp.Body.Close()
		if readErr != nil {
			excluded[rt.slot.ID] = true
			continue
		}

		contentEnc := resp.Header.Get("Content-Encoding")
		bodyBytes, decoded := decodeCompressedBody(contentEnc, rawBody)
		ct := resp.Header.Get("Content-Type")

		if isJSI18nPath(rewrittenPath) && (!decoded || resp.StatusCode != 200 || strings.Contains(strings.ToLower(ct), "text/html") || strings.Contains(strings.ToLower(ct), "application/json")) {
			log.Printf("[SMO] jsi18n fallback wid=%d slot=%d status=%d ct=%s", st.websiteID, rt.slot.ID, resp.StatusCode, ct)
			bodyBytes = []byte("/* jsi18n unavailable */\n")
			ct = "application/javascript; charset=utf-8"
			resp.StatusCode = 200
			decoded = true
			contentEnc = ""
		}

		if !isCDN && decoded {
			// Never serve "You have too many active sessions" HTML to the browser — activate & retry or failover
			lowerSample := strings.ToLower(string(bodyBytes))
			if strings.Contains(lowerSample, "you have too many active sessions") || strings.Contains(lowerSample, "multi-login activity may result") {
				if activateSlotSession(st, rt) {
					continue
				}
				excluded[rt.slot.ID] = true
				st.markSlotDown(rt, "multilogin_html_wall", panelUser, panelIP)
				continue
			}
			if bad, why := isLoggedOutBody(resp.StatusCode, rewrittenPath, ct, bodyBytes); bad {
				log.Printf("[SMO] logout body wid=%d slot=%d path=%s status=%d ct=%s reason=%s", st.websiteID, rt.slot.ID, rewrittenPath, resp.StatusCode, ct, why)
				excluded[rt.slot.ID] = true
				st.markSlotDown(rt, why, panelUser, panelIP)
				continue
			}
		}

		// Save static CDN asset to 72h disk cache
		if cdnKey != "" && resp.StatusCode == 200 && len(bodyBytes) > 0 && len(bodyBytes) <= cdnCacheMax && decoded {
			storeCDNCacheKey(cdnKey, resp.StatusCode, ct, bodyBytes)
		}

		// Rewrite HTML/JS/CSS/JSON URLs & inject switcher + export-tool on HTML
		lowerCT := strings.ToLower(ct)
		isHTML := strings.Contains(lowerCT, "text/html")
		isText := isHTML || strings.Contains(lowerCT, "javascript") || strings.Contains(lowerCT, "text/css") || strings.Contains(lowerCT, "application/json")
		finalBody := bodyBytes
		if decoded && isText {
			s := rewriteProxiedBody(string(bodyBytes), proxyHost, proxyOrigin)
			if isHTML {
				// Server-side HTML removal: completely strip right-side Semrush account/profile header BEFORE browser receives it!
				s = stripDivByClass(s, "snav-header__end")
				s = injectProOverlay(s)
				injected := buildInjectedScripts(proxyHost, proxyOrigin)
				if idx := strings.Index(strings.ToLower(s), "</head>"); idx >= 0 {
					s = s[:idx] + injected + s[idx:]
				} else if idx := strings.LastIndex(strings.ToLower(s), "</body>"); idx >= 0 {
					s = s[:idx] + injected + s[idx:]
				} else {
					s += injected
				}
			}
			finalBody = []byte(s)
		}

		// Copy safe response headers — STRIP ALL upstream Set-Cookie & CSP/X-Frame blockers!
		for k, vals := range resp.Header {
			lk := strings.ToLower(k)
			if lk == "set-cookie" || lk == "content-length" || lk == "content-encoding" || lk == "content-security-policy" || lk == "content-security-policy-report-only" || lk == "x-frame-options" || lk == "strict-transport-security" || lk == "transfer-encoding" {
				continue
			}
			if lk == "location" && len(vals) > 0 {
				w.Header().Set("Location", rewriteBodyStrings(vals[0], proxyHost, proxyOrigin))
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}

		// Browser cache for static CDN assets
		if isCDN && resp.StatusCode == 200 {
			w.Header().Set("Cache-Control", cdnBrowserCacheControl())
		}

		// Set ONLY our own HttpOnly sticky slot cookie (zero Semrush cookie leak!)
		if !isCDN && preferredID != rt.slot.ID {
			http.SetCookie(w, &http.Cookie{
				Name:     "smo_slot",
				Value:    strconv.Itoa(rt.slot.ID),
				Path:     "/",
				HttpOnly: true,
				SameSite: http.SameSiteLaxMode,
				MaxAge:   86400 * 7,
			})
		}

		if !decoded && contentEnc != "" {
			w.Header().Set("Content-Encoding", contentEnc)
		}
		w.Header().Set("Content-Length", strconv.Itoa(len(finalBody)))
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(finalBody)
		return
	}

	renderNoSlot(w, st)
}

func main() {
	panelAPIURL = envOr("PANEL_API_URL", "http://127.0.0.1:18090")
	panelAPISecret = envOr("PANEL_API_SECRET", "")
	listenAddr = envOr("LISTEN_ADDR", "127.0.0.1:8097")
	defaultWid, _ := strconv.Atoi(envOr("WEBSITE_ID", "115"))
	if defaultWid <= 0 {
		defaultWid = 115
	}
	hub = newPoolHub(defaultWid)
	gateEnabled := strings.EqualFold(envOr("REQUIRE_ACCESS_GATE", "true"), "true")
	gate = newAccessGate(panelAPIURL, gateEnabled)

	initCDNCacheDir()
	startCDNCacheSweep()
	hub.refreshWid(defaultWid)
	go func() {
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		for range ticker.C {
			hub.refreshAllKnown()
		}
	}()

	srv := &http.Server{
		Addr:              listenAddr,
		Handler:           http.HandlerFunc(handleProxy),
		ReadHeaderTimeout: 15 * time.Second,
	}
	log.Printf("[SMO] Semrush Official Pool Proxy listening on http://%s (default_website_id=%d host-isolated, panel=%s)", listenAddr, defaultWid, panelAPIURL)
	log.Fatal(srv.ListenAndServe())
}
