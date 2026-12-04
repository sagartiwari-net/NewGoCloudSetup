package main

import (
	"bytes"
	"compress/gzip"
	"crypto/tls"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/andybalholm/brotli"

	"recloud.dev/cdncache"
)

var (
	upstreamClient = &http.Client{
		Timeout: 90 * time.Second,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
			MaxIdleConns:        64,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 15 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	// 5StarSeoTools gateway + Semrush CDN/app hosts.
	fiveStarHost     = regexp.MustCompile(`(?i)https?://(?:[a-z0-9-]+\.)*5starseotools\.com`)
	fiveStarProtoRel = regexp.MustCompile(`(?i)//(?:[a-z0-9-]+\.)*5starseotools\.com`)
	semrushInHost    = regexp.MustCompile(`(?i)https?://(?:[a-z0-9-]+\.)*semrush\.com\.in`)
	semrushHost      = regexp.MustCompile(`(?i)https?://(?:[a-z0-9-]+\.)*semrush\.com`)
	cookieDomainJSON = regexp.MustCompile(`(?i)("cookie_domain"\s*:\s*")\.[^"]+(")`)
)

func publicOrigin(r *http.Request, cfg Config) string {
	scheme := strings.TrimSpace(cfg.PublicScheme)
	if scheme == "" {
		scheme = "http"
	}
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); fwd != "" {
		scheme = strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	host := strings.TrimSpace(r.Host)
	if host == "" {
		host = cfg.PublicHost
	}
	return scheme + "://" + host
}

func hostIsIP(host string) bool {
	host = strings.TrimSpace(host)
	if host == "" {
		return false
	}
	// Strip port for bracketless IPv4 / hostname checks.
	if i := strings.Index(host, ":"); i >= 0 {
		host = host[:i]
	}
	if host == "localhost" {
		return true
	}
	dots := 0
	for _, c := range host {
		if c == '.' {
			dots++
			continue
		}
		if c < '0' || c > '9' {
			return false
		}
	}
	return dots == 3
}

// rewriteText maps 5StarSeoTools + Semrush absolute URLs onto the public origin.
// Local IP origins skip Domain= cookie rewrites (browsers reject .127.0.0.1).
func rewriteText(body []byte, upstreamHost, origin string) []byte {
	if len(body) == 0 || upstreamHost == "" || origin == "" {
		return body
	}
	hostOnly := origin
	if i := strings.Index(origin, "://"); i >= 0 {
		hostOnly = origin[i+3:]
	}
	cookieDomain := hostOnly
	if i := strings.Index(cookieDomain, ":"); i >= 0 {
		cookieDomain = cookieDomain[:i]
	}
	s := string(body)
	s = strings.ReplaceAll(s, "https://"+upstreamHost, origin)
	s = strings.ReplaceAll(s, "http://"+upstreamHost, origin)
	s = strings.ReplaceAll(s, "//"+upstreamHost, "//"+hostOnly)
	s = strings.ReplaceAll(s, `"`+upstreamHost+`"`, `"`+hostOnly+`"`)
	s = strings.ReplaceAll(s, `'`+upstreamHost+`'`, `'`+hostOnly+`'`)
	s = strings.ReplaceAll(s, "https://localhost", origin)
	s = strings.ReplaceAll(s, "http://localhost", origin)
	// Keep member/login portal host intact so logout 302s don't loop onto us.
	s = strings.ReplaceAll(s, "member.5starseotools.com", "__TM_MEMBER_HOST__")
	s = fiveStarHost.ReplaceAllString(s, origin)
	s = fiveStarProtoRel.ReplaceAllString(s, "//"+hostOnly)
	s = strings.ReplaceAll(s, "__TM_MEMBER_HOST__", "member.5starseotools.com")
	s = strings.ReplaceAll(s, upstreamHost, hostOnly)
	s = semrushInHost.ReplaceAllString(s, origin)
	s = semrushHost.ReplaceAllString(s, origin)
	// NEVER blanket-replace ".semrush.com" / ".5starseotools.com" — that turns
	// gateway paths like /___sd/static.semrush.com/... into broken hosts and
	// only happens on real DNS public_host (local IP skips it → local looked fine).
	if !hostIsIP(cookieDomain) {
		s = cookieDomainJSON.ReplaceAllString(s, "${1}."+cookieDomain+"${2}")
	}
	return []byte(rewriteFiveStarBrand(s))
}

// rewriteFiveStarBrand swaps gateway logo copy for Change Account (panel mode).
func rewriteFiveStarBrand(s string) string {
	replacements := [][2]string{
		{`Semrush<small>by 5StarSeoTools</small>`, `Change Account<small>👉🏻</small>`},
		{`Semrush<small>By 5StarSeoTools</small>`, `Change Account<small>👉🏻</small>`},
		{`aria-label=\"Semrush by 5StarSeoTools\"`, `aria-label=\"Change Account\"`},
		{`aria-label="Semrush by 5StarSeoTools"`, `aria-label="Change Account"`},
		{`aria-label='Semrush by 5StarSeoTools'`, `aria-label='Change Account'`},
	}
	for _, pair := range replacements {
		s = strings.ReplaceAll(s, pair[0], pair[1])
	}
	return s
}

// stripFiveStarVendorCSS removes upstream watermark / header-brand <style> blocks
// (often malformed as <style><style>…</style>).
var fiveStarVendorStyleRE = regexp.MustCompile(`(?is)<style\b[^>]*>(?:\s*<style\b[^>]*>)?[\s\S]*?(?:This Semrush Is from 5starseotools\.com|content:\s*"5starseotools\.com")[\s\S]*?</style>`)

var mughalBadgeRE = regexp.MustCompile(`(?is)<div\b[^>]*\bid\s*=\s*["']mughal-badge["'][^>]*>[\s\S]*?</div>`)

func stripFiveStarVendorCSS(body []byte) []byte {
	if bytes.Contains(body, []byte("mughal-badge")) || bytes.Contains(body, []byte("mughalseotools.com")) {
		body = mughalBadgeRE.ReplaceAll(body, nil)
	}
	if !bytes.Contains(body, []byte("5starseotools.com")) {
		return body
	}
	return fiveStarVendorStyleRE.ReplaceAll(body, nil)
}

func injectBrandHTML(body []byte) []byte {
	body = stripFiveStarVendorCSS(body)
	if bytes.Contains(body, []byte("data-tm-cleanup")) {
		return body
	}
	script := []byte(cleanupPageScript())
	lower := bytes.ToLower(body)
	if h := bytes.Index(lower, []byte("<head")); h >= 0 {
		if gt := bytes.IndexByte(lower[h:], '>'); gt >= 0 {
			at := h + gt + 1
			out := make([]byte, 0, len(body)+len(script))
			out = append(out, body[:at]...)
			out = append(out, script...)
			out = append(out, body[at:]...)
			return out
		}
	}
	return append(script, body...)
}

func cleanupPageScript() string {
	return `<style data-tm-cleanup>
#srf-browser-unhappy,.srf-browser-unhappy,.srf-layout__notification{display:none!important}
.snav-header__end,.srf-header__end{display:none!important}
#mughal-badge,[id*="mughal" i],a[href*="mughalseotools.com"]{display:none!important;visibility:hidden!important;opacity:0!important;pointer-events:none!important}
.ch2,.ch2-container,#ch2-dialog,.ch2-dialog,.ch2-visible,[data-region="c1"],
#cookiehub,div[id*="cookiehub" i],div[class*="cookiehub" i],
#onetrust-banner-sdk,.ot-sdk-container{display:none!important;visibility:hidden!important;opacity:0!important;pointer-events:none!important}
body::before,body::after,.srf-header__end::before,.srf-header__end::after{content:none!important;display:none!important}
</style><script data-tm-cleanup>
(function(){
  try{
    window.cookiehub=window.cookiehub||{};
    window.cookiehub.hasConsented=function(){return true;};
    window.cookiehub.hasConsent=function(){return true;};
    window.cookiehub.load=function(){};
    window.cookiehub.allowAll=function(){};
    window.cookiehub.denyAll=function(){};
    window.cookiehub.openSettings=function(){};
    window.cookiehub.closeSettings=function(){};
    window.cookiehub.on=function(){};
  }catch(e){}
  function nuke(el){
    if(!el||el===document.body||el===document.documentElement)return;
    try{
      el.style.setProperty("display","none","important");
      el.style.setProperty("visibility","hidden","important");
      el.style.setProperty("opacity","0","important");
      el.style.setProperty("pointer-events","none","important");
      el.remove();
    }catch(e){}
  }
  function hideNoise(){
    document.querySelectorAll("#srf-browser-unhappy,.srf-browser-unhappy,.snav-header__end,.srf-header__end,#mughal-badge,[id*='mughal' i],a[href*='mughalseotools.com'],.ch2,.ch2-container,#ch2-dialog,.ch2-dialog,.ch2-visible,#cookiehub,[id*='cookiehub' i],[class*='cookiehub' i]").forEach(nuke);
    var btn=document.getElementById("srf-browser-unhappy-btn-close");
    if(btn)try{btn.click();}catch(e){}
    document.querySelectorAll("button,a").forEach(function(el){
      var t=(el.textContent||"").trim().toLowerCase();
      if(t==="allow all cookies"||t==="allow all"||t==="deny all"){
        var box=el.closest(".ch2,.ch2-container,#ch2-dialog,[class*='cookie'],[id*='cookie']")||el.parentElement;
        nuke(box); nuke(el);
      }
    });
  }
  hideNoise();
  try{new MutationObserver(hideNoise).observe(document.documentElement,{childList:true,subtree:true});}catch(e){}
  setInterval(hideNoise,800);
})();
</script>`
}

func rewriteOutbound(body []byte, upstreamOrigin, public string) []byte {
	if len(body) == 0 || upstreamOrigin == "" || public == "" {
		return body
	}
	host := public
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	upHost := upstreamOrigin
	if i := strings.Index(upHost, "://"); i >= 0 {
		upHost = upHost[i+3:]
	}
	s := strings.ReplaceAll(string(body), public, upstreamOrigin)
	s = strings.ReplaceAll(s, host, upHost)
	return []byte(s)
}

func rewriteLocation(loc, upstreamHost, origin string) string {
	return string(rewriteText([]byte(loc), upstreamHost, origin))
}

func shouldRewriteBody(contentType string) bool {
	ct := strings.ToLower(contentType)
	return strings.Contains(ct, "text/") ||
		strings.Contains(ct, "javascript") ||
		strings.Contains(ct, "json") ||
		strings.Contains(ct, "xml") ||
		strings.Contains(ct, "svg")
}

func isCacheableStaticPath(path string) bool {
	p := path
	if i := strings.Index(p, "?"); i >= 0 {
		p = p[:i]
	}
	p = strings.ToLower(p)
	if strings.HasPrefix(p, "/__static__/") || strings.HasPrefix(p, "/_static/") ||
		strings.HasPrefix(p, "/static-semrush-com/") || strings.HasPrefix(p, "/___sd/") {
		return true
	}
	for _, ext := range []string{".js", ".css", ".woff2", ".woff", ".ttf", ".eot", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp"} {
		if strings.HasSuffix(p, ext) {
			return true
		}
	}
	return false
}

func readUpstreamBody(resp *http.Response) ([]byte, error) {
	var reader io.Reader = resp.Body
	switch strings.ToLower(resp.Header.Get("Content-Encoding")) {
	case "gzip":
		gr, err := gzip.NewReader(resp.Body)
		if err != nil {
			return nil, err
		}
		defer gr.Close()
		reader = gr
	case "br":
		reader = brotli.NewReader(resp.Body)
	}
	return io.ReadAll(io.LimitReader(reader, 20<<20))
}

func proxyUpstream(w http.ResponseWriter, r *http.Request, cfg Config, acc ToolAccount) {
	base, err := url.Parse(liveUpstream(cfg))
	if err != nil || base.Host == "" {
		http.Error(w, "Upstream URL is not configured", http.StatusBadGateway)
		return
	}
	target := *base
	target.Path = r.URL.Path
	target.RawPath = r.URL.RawPath
	target.RawQuery = r.URL.RawQuery
	origin := publicOrigin(r, cfg)
	cdnKey := cdncache.RequestKey(r, isCacheableStaticPath(r.URL.Path))
	if cdncache.Serve(w, r, cdnKey) {
		return
	}
	if cdnKey != "" {
		defer cdncache.Complete(cdnKey)
	}

	var body io.Reader
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 20<<20))
		if err != nil {
			http.Error(w, "Bad request", http.StatusBadRequest)
			return
		}
		if shouldRewriteBody(r.Header.Get("Content-Type")) {
			raw = rewriteOutbound(raw, base.Scheme+"://"+base.Host, origin)
		}
		body = bytes.NewReader(raw)
	}
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, target.String(), body)
	if err != nil {
		http.Error(w, "Bad gateway", http.StatusBadGateway)
		return
	}
	copyRequestHeaders(upReq, r)
	upReq.Host = base.Host
	upReq.Header.Set("Host", base.Host)
	upReq.Header.Set("Origin", base.Scheme+"://"+base.Host)
	if ref := r.Referer(); ref != "" {
		upReq.Header.Set("Referer", string(rewriteOutbound([]byte(ref), base.Scheme+"://"+base.Host, origin)))
	} else {
		upReq.Header.Set("Referer", base.Scheme+"://"+base.Host+"/")
	}
	if acc.Cookie != "" {
		upReq.Header.Set("Cookie", acc.Cookie)
	} else {
		upReq.Header.Del("Cookie")
	}
	upReq.Header.Set("Accept-Encoding", "gzip, deflate, br")
	if upReq.Header.Get("User-Agent") == "" {
		upReq.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/120.0.0.0 Safari/537.36")
	}
	// Drop proxy/browser hop headers — sem1 WAF returns a tiny "403 Forbidden"
	// page when X-Forwarded-* / Sec-Fetch-* from our public host leak upstream.
	for _, hname := range []string{
		"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Forwarded-Port",
		"X-Real-IP", "Forwarded", "Via", "True-Client-IP", "CF-Connecting-IP",
		"CF-Ray", "CF-IPCountry", "CF-Visitor", "CDN-Loop",
		"X-Device-Fp", "X-Device-Proof",
		"Sec-Fetch-Site", "Sec-Fetch-Mode", "Sec-Fetch-Dest", "Sec-Fetch-User",
	} {
		upReq.Header.Del(hname)
	}

	resp, err := upstreamClient.Do(upReq)
	if err != nil {
		log.Printf("[UP] %s %s: %v", r.Method, r.URL.Path, err)
		http.Error(w, "Upstream unavailable", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()

	payload, err := readUpstreamBody(resp)
	if err != nil {
		http.Error(w, "Upstream unreadable", http.StatusBadGateway)
		return
	}
	ct := resp.Header.Get("Content-Type")
	if (ct == "" || strings.Contains(strings.ToLower(ct), "text/html")) &&
		len(payload) < 8000 && bytes.Contains(bytes.ToLower(payload), []byte("403 forbidden")) {
		log.Printf("[UP] %s %s upstream_status=%d size=%d body looks like 403 page cookie_len=%d",
			r.Method, r.URL.Path, resp.StatusCode, len(payload), len(acc.Cookie))
	}
	rawLoc := resp.Header.Get("Location")
	loc := rawLoc
	if loc != "" {
		loc = rewriteLocation(loc, base.Host, origin)
	}
	// Dead PHPSESSID → member/login bounce. Don't rewrite onto our origin.
	if resp.StatusCode >= 300 && resp.StatusCode < 400 &&
		(isMemberLogout(rawLoc) || isReturnURLBounce(r, rawLoc, origin) ||
			isReturnURLBounce(r, loc, origin) || homeRedirectLoop(r.URL.Path, loc, origin)) {
		token := sessionTokenFromRequest(r)
		_, _ = noteLogout(cfg, r, acc, token, "session_expired")
		renderLoggedOutPage(w, cfg)
		return
	}
	if shouldRewriteBody(ct) && len(payload) > 0 && len(payload) <= 8<<20 {
		payload = rewriteText(payload, base.Host, origin)
	}
	if bodyLooksLoggedOut(payload) {
		token := sessionTokenFromRequest(r)
		switched, _ := noteLogout(cfg, r, acc, token, "session_expired")
		homePathOnly := strings.SplitN(strings.TrimSpace(cfg.HomePath), "?", 2)[0]
		if switched && homePathOnly != "" && homePathOnly != "/" && !strings.EqualFold(homePathOnly, r.URL.Path) {
			http.Redirect(w, r, cfg.HomePath, http.StatusFound)
			return
		}
		renderLoggedOutPage(w, cfg)
		return
	}
	if strings.Contains(strings.ToLower(ct), "text/html") {
		// Always strip vendor watermark CSS + inject UX cleanup on HTML
		// (not only Sec-Fetch navigate — curl/prefetch must get the same page).
		payload = injectBrandHTML(payload)
		// Device lock JS only in panel mode. Local bypass must not inject it or
		// the browser redirects to /__tm_access_denied (no tm_device_proof yet).
		if usesPanelAccountMode(cfg) && isDocumentNavigation(r) {
			payload = injectDeviceHTML(payload)
		}
	}

	if cdnKey != "" && resp.StatusCode == http.StatusOK {
		cdncache.Store(cdnKey, resp.StatusCode, ct, payload)
		if cdncache.ServeDisk(w, r, cdnKey) {
			return
		}
	}

	h := w.Header()
	copyResponseHeaders(h, resp.Header, base.Host, origin)
	// Static assets: Ahrefs-style long browser cache. HTML/API stay uncached.
	if cdnKey != "" {
		h.Set("Cache-Control", cdncache.CacheControl(cdnKey))
		h.Del("Pragma")
	} else {
		h.Set("Cache-Control", "no-store")
		h.Set("Pragma", "no-cache")
	}
	h.Del("Content-Encoding")
	h.Del("Content-Length")
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = w.Write(payload)
	}
}

func copyRequestHeaders(dst *http.Request, src *http.Request) {
	for key, values := range src.Header {
		lk := strings.ToLower(key)
		switch lk {
		case "cookie", "host", "content-length", "accept-encoding", "connection", "upgrade", "proxy-connection",
			"x-device-fp", "x-device-proof",
			"x-forwarded-for", "x-forwarded-host", "x-forwarded-proto", "x-forwarded-port",
			"x-real-ip", "forwarded", "via", "true-client-ip",
			"cf-connecting-ip", "cf-ray", "cf-ipcountry", "cf-visitor", "cdn-loop",
			"sec-fetch-site", "sec-fetch-mode", "sec-fetch-dest", "sec-fetch-user":
			continue
		}
		for _, v := range values {
			dst.Header.Add(key, v)
		}
	}
}

func copyResponseHeaders(dst, src http.Header, upstreamHost, origin string) {
	httpOrigin := strings.HasPrefix(strings.ToLower(strings.TrimSpace(origin)), "http://")
	for key, values := range src {
		lk := strings.ToLower(key)
		switch lk {
		case "content-length", "content-encoding", "transfer-encoding", "connection", "keep-alive", "proxy-authenticate", "proxy-authorization", "trailer", "upgrade":
			continue
		case "content-security-policy", "content-security-policy-report-only":
			// Upstream sends upgrade-insecure-requests. On local http:// that forces
			// https://127.0.0.1 and Domain Overview never leaves the spinner.
			if httpOrigin {
				continue
			}
		case "set-cookie":
			for _, v := range values {
				if rewritten, ok := rewriteSetCookie(v, upstreamHost, origin); ok {
					dst.Add("Set-Cookie", rewritten)
				}
			}
			continue
		case "location":
			for _, v := range values {
				dst.Add("Location", rewriteLocation(v, upstreamHost, origin))
			}
			continue
		}
		for _, v := range values {
			dst.Add(key, v)
		}
	}
}

func rewriteSetCookie(raw, upstreamHost, origin string) (string, bool) {
	parts := strings.Split(raw, ";")
	if len(parts) == 0 {
		return "", false
	}
	name := strings.TrimSpace(strings.SplitN(parts[0], "=", 2)[0])
	switch strings.ToLower(name) {
	case "proxy_token", "ct_session":
		return "", false
	}
	host := origin
	if i := strings.Index(host, "://"); i >= 0 {
		host = host[i+3:]
	}
	if i := strings.Index(host, ":"); i >= 0 {
		host = host[:i]
	}
	out := []string{parts[0]}
	for _, part := range parts[1:] {
		p := strings.TrimSpace(part)
		if len(p) >= 7 && strings.EqualFold(p[:7], "domain=") {
			// Browsers reject Domain=<IP>; drop Domain so the cookie is host-only.
			if hostIsIP(host) {
				continue
			}
			out = append(out, "Domain="+host)
			continue
		}
		out = append(out, part)
	}
	_ = upstreamHost
	return strings.Join(out, ";"), true
}
