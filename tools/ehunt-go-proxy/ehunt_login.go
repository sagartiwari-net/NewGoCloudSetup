package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ehuntBrowserAuthCookies returns the cookies the EHunt SPA must read from
// document.cookie. The app treats a missing token as logged out about a second
// after the dashboard paints, then sends Authorization from that cookie.
// Server session cookies stay on the proxy and are not copied here.
func ehuntBrowserAuthCookies(accountCookie string, secure bool) []*http.Cookie {
	token := cookieHeaderValue(accountCookie, "token")
	if token == "" {
		return nil
	}
	names := []string{"token", "local_username", "plan", "ZFSESSID"}
	out := make([]*http.Cookie, 0, len(names))
	for _, name := range names {
		value := cookieHeaderValue(accountCookie, name)
		if value == "" {
			continue
		}
		out = append(out, &http.Cookie{
			Name:     name,
			Value:    value,
			Path:     "/",
			Secure:   secure,
			HttpOnly: name == "ZFSESSID",
			SameSite: http.SameSiteLaxMode,
		})
	}
	return out
}

// ehuntBodyIsJSON catches EHunt plugin APIs that return JSON with a text/html
// content type. Treating those bodies as HTML prepends the download banner and
// the extension login call can no longer parse the token response.
func ehuntBodyIsJSON(contentType string, body []byte) bool {
	if strings.Contains(strings.ToLower(contentType), "json") {
		return true
	}
	trimmed := bytes.TrimSpace(body)
	return len(trimmed) > 0 && (trimmed[0] == '{' || trimmed[0] == '[')
}

// ehuntRequestPublicHost keeps a local extension login on the host Chrome opened.
// 127.0.0.1 and eht.localhost are different cookie hosts, and rewriting one page
// onto the other leaves the extension login page without its CSS or session.
func ehuntRequestPublicHost(r *http.Request, cfg Config) string {
	fallback := tenantPublicHost(r, cfg)
	if r == nil {
		return fallback
	}
	raw := strings.TrimSpace(r.Host)
	if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" {
		raw = strings.TrimSpace(strings.Split(fwd, ",")[0])
	}
	host, port, err := net.SplitHostPort(raw)
	if err != nil {
		host = raw
		port = ""
	}
	if !panelHostIsLocal(host) {
		return fallback
	}
	if port == "" {
		if _, cfgPort, cfgErr := net.SplitHostPort(strings.TrimSpace(cfg.PublicHost)); cfgErr == nil {
			port = cfgPort
		}
	}
	if port != "" && port != "80" && port != "443" {
		return host + ":" + port
	}
	if host == "" {
		return fallback
	}
	return host
}

// ehuntLoginRedirect sends the extension login tab to the already signed-in
// dashboard. The EHunt login form asks for the upstream password, which this
// proxy session does not collect.
func ehuntLoginRedirect(path, accountCookie, homePath string) string {
	if path != "/user/login" {
		return ""
	}
	if cookieHeaderValue(accountCookie, "token") == "" {
		return ""
	}
	if strings.TrimSpace(homePath) == "" {
		return "/dashboard-v2"
	}
	return homePath
}

// ehuntLoginRedirectUnlessOffline keeps /user/login on the login page when the
// mapped EHunt session is already forced offline. Bouncing that page back to
// the dashboard makes the SPA open login again, and the tab reloads forever.
func ehuntLoginRedirectUnlessOffline(path, accountCookie, homePath string, forcedOffline bool) string {
	if forcedOffline {
		return ""
	}
	return ehuntLoginRedirect(path, accountCookie, homePath)
}

// patchEHuntForcedOfflineRedirect stops EHunt from wiping the token and
// reloading /user/login when the shared upstream session is forced offline.
// Chrome keeps location.replace as a frozen own property, so a page script
// cannot swallow that navigation. The mapped cookie is already dead; bouncing
// to the EHunt login form cannot sign the panel user back in.
func patchEHuntForcedOfflineRedirect(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	old := []byte(`Gm=e=>{const t=pD(e),r=mD(e);if(!t&&!r)return!1;if(Bm)return!0;Bm=!0;const{clearToken:o}=Cn();o();const n=Fi(),a=n(t?{path:"/user/login",query:{dis:"1"}}:"/user/login");return window.location.replace(a),!0}`)
	if !bytes.Contains(body, old) {
		return body
	}
	return bytes.ReplaceAll(body, old, []byte(`Gm=e=>{return!1}`))
}

func ehuntBodyForcedOffline(body []byte) bool {
	var payload struct {
		Code int `json:"code"`
	}
	if json.Unmarshal(bytes.TrimSpace(body), &payload) != nil {
		return false
	}
	return payload.Code == 10001
}

func ehuntForcedOfflineStayScript() string {
	return `<script data-ehunt-stay="1">(function(){
  if (window.__ehuntStayLogin) return;
  window.__ehuntStayLogin = true;
  function loginNav(u){
    try {
      var path = new URL(String(u||""), location.origin).pathname.replace(/\/+$/, "");
      return path === "/user/login" || path.endsWith("/user/login");
    } catch (e) { return false; }
  }
  function wrap(obj, name){
    var orig = obj && obj[name];
    if (typeof orig !== "function") return;
    try {
      obj[name] = function(u){
        if (loginNav(u)) return;
        return orig.apply(this, arguments);
      };
    } catch (e) {}
  }
  function hookHref(obj){
    var desc = Object.getOwnPropertyDescriptor(obj, "href");
    if (!desc || !desc.set) return;
    try {
      Object.defineProperty(obj, "href", {
        configurable: true,
        enumerable: true,
        get: function(){ return desc.get.call(this); },
        set: function(u){ if (loginNav(u)) return; return desc.set.call(this, u); }
      });
    } catch (e) {}
  }
  wrap(location, "replace");
  wrap(location, "assign");
  wrap(Location.prototype, "replace");
  wrap(Location.prototype, "assign");
  hookHref(location);
  hookHref(Location.prototype);
})();</script>`
}

type ehuntOfflineCacheEntry struct {
	offline bool
	until   time.Time
}

var ehuntOfflineCache sync.Map

func ehuntAuthCookieHeader(accountCookie string) string {
	var parts []string
	for _, name := range []string{"token", "ZFSESSID", "sbox-guid"} {
		if value := cookieHeaderValue(accountCookie, name); value != "" {
			parts = append(parts, name+"="+value)
		}
	}
	return strings.Join(parts, "; ")
}

func ehuntUpstreamForcedOffline(accountCookie, targetURL string) bool {
	token := cookieHeaderValue(accountCookie, "token")
	if token == "" || strings.TrimSpace(targetURL) == "" {
		return false
	}
	sum := sha256.Sum256([]byte(token))
	key := hex.EncodeToString(sum[:8])
	if raw, ok := ehuntOfflineCache.Load(key); ok {
		entry := raw.(ehuntOfflineCacheEntry)
		if time.Now().Before(entry.until) {
			return entry.offline
		}
	}
	offline := ehuntProbeForcedOffline(accountCookie, targetURL)
	ehuntOfflineCache.Store(key, ehuntOfflineCacheEntry{offline: offline, until: time.Now().Add(20 * time.Second)})
	return offline
}

func ehuntProbeForcedOffline(accountCookie, targetURL string) bool {
	endpoint := strings.TrimRight(targetURL, "/") + "/api/auth/get-token"
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return false
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Mozilla/5.0")
	if cookie := ehuntAuthCookieHeader(accountCookie); cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	applyEHuntAuthorization(req, accountCookie)
	resp, err := httpClient.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return false
	}
	return ehuntBodyForcedOffline(body)
}

func setEHuntBrowserAuthCookies(w http.ResponseWriter, accountCookie, publicScheme, host string) {
	secure := strings.EqualFold(publicScheme, "https")
	cookies := ehuntBrowserAuthCookies(accountCookie, secure)
	if len(cookies) == 0 {
		clearEHuntBrowserAuthCookies(w, secure, host)
		return
	}
	for _, cookie := range cookies {
		http.SetCookie(w, cookie)
	}
}

func clearEHuntBrowserAuthCookies(w http.ResponseWriter, secure bool, host string) {
	domain := ehuntCookieDomain(host)
	for _, name := range []string{"token", "local_username", "plan", "ZFSESSID"} {
		expire := func(cookieDomain string) {
			http.SetCookie(w, &http.Cookie{
				Name:     name,
				Value:    "",
				Path:     "/",
				Domain:   cookieDomain,
				MaxAge:   -1,
				Secure:   secure,
				HttpOnly: name == "ZFSESSID",
				SameSite: http.SameSiteLaxMode,
			})
		}
		expire("")
		if domain != "" {
			expire(domain)
		}
	}
}

func ehuntCookieDomain(host string) string {
	host = strings.TrimSpace(host)
	if host == "" {
		return ""
	}
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "" || strings.Contains(host, ":") || net.ParseIP(host) != nil {
		return ""
	}
	return host
}

// applyEHuntAuthorization fills the Authorization header EHunt APIs require.
// Cookie auth alone returns {"code":10001,"msg":"No Valid Token"} on
// subscription calls. The SPA sends the token cookie as Authorization.
func applyEHuntAuthorization(req *http.Request, accountCookie string) {
	if req == nil {
		return
	}
	if strings.TrimSpace(req.Header.Get("Authorization")) != "" {
		return
	}
	token := cookieHeaderValue(accountCookie, "token")
	if token == "" {
		return
	}
	req.Header.Set("Authorization", token)
}

func cookieHeaderValue(header, name string) string {
	if header == "" || name == "" {
		return ""
	}
	for _, part := range strings.Split(header, ";") {
		part = strings.TrimSpace(part)
		prefix := name + "="
		if strings.HasPrefix(part, prefix) {
			return strings.TrimSpace(strings.TrimPrefix(part, prefix))
		}
	}
	return ""
}

// patchEHuntCookieHost removes a local port from hostname and cookie-domain
// literals. location.hostname never includes the port, and a cookie Domain
// cannot contain one. URL hosts keep the port so requests stay on the proxy.
func patchEHuntCookieHost(body []byte, publicHost string) []byte {
	host, port, err := net.SplitHostPort(strings.TrimSpace(publicHost))
	if err != nil || host == "" || port == "" || len(body) == 0 {
		return body
	}
	replacer := strings.NewReplacer(
		`"`+publicHost+`"`, `"`+host+`"`,
		`".`+publicHost+`"`, `".`+host+`"`,
		`'`+publicHost+`'`, `'`+host+`'`,
		`'.`+publicHost+`'`, `'.`+host+`'`,
	)
	return []byte(replacer.Replace(string(body)))
}

func patchEHuntLocalUsernameCookie(body []byte, publicScheme string) []byte {
	if len(body) == 0 || strings.EqualFold(publicScheme, "https") {
		return body
	}
	return []byte(strings.ReplaceAll(
		string(body),
		`xo("local_username",{sameSite:"strict",secure:!0,path:"/"})`,
		`xo("local_username",{sameSite:"strict",secure:!1,path:"/"})`,
	))
}

func patchEHuntLoginScripts(body []byte, publicHost, publicScheme string) []byte {
	body = patchEHuntCookieHost(body, publicHost)
	body = patchEHuntLocalUsernameCookie(body, publicScheme)
	return body
}
