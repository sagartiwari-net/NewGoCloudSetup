package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Cloudflare ties __cf_bm and cf_clearance to the address and browser they
// were issued for. Every visitor of every account therefore keeps their own
// copy, as a browser would. With one copy per account, a pass refused for one
// visitor was sent for everybody else too.
type cookieOwner struct {
	accountID int
	session   string
}

type cookieScope struct {
	owner cookieOwner
	state string
}

const cookieScopeKey contextKey = "cookie_scope"

// newCookieScope changes when the account's address, browser or saved login
// changes, so saving the account in the panel always wins over what was
// remembered for the previous one.
func newCookieScope(acc ToolAccount, session, baseCookie string) cookieScope {
	saved := cookieHeaderToMap(baseCookie)
	sum := sha256.Sum256([]byte(strings.Join([]string{
		strings.TrimSpace(acc.Proxy), acc.UserAgent, saved["cf_clearance"], saved["__cf_bm"], acc.CookieSavedAt,
	}, "\x00")))
	return cookieScope{owner: cookieOwner{acc.ID, session}, state: hex.EncodeToString(sum[:8])}
}

// dropIdleCookies forgets visitors who have been away. localCookieMu is held.
func dropIdleCookies(now time.Time) {
	for owner, saved := range localCookieOverlay {
		if now.Sub(saved.usedAt) > 3*time.Hour {
			delete(localCookieOverlay, owner)
		}
	}
}

func withCookieScope(ctx context.Context, scope cookieScope) context.Context {
	return context.WithValue(ctx, cookieScopeKey, scope)
}

// cookieScopeFrom reports false for requests that carry no account, such as
// static files. Their cookies must not reach any account.
func cookieScopeFrom(ctx context.Context) (cookieScope, bool) {
	scope, ok := ctx.Value(cookieScopeKey).(cookieScope)
	return scope, ok
}

// quillbotAccountCookie returns the Cookie header for a saved login. A Firebase
// dump is JSON; only its "cookies" part, when present, is a cookie.
func quillbotAccountCookie(raw string) string {
	if !isIndexedDBSession(raw) {
		return parseCookieFromDB(raw)
	}
	var dump struct {
		Cookies json.RawMessage `json:"cookies"`
	}
	if json.Unmarshal([]byte(strings.TrimSpace(raw)), &dump) != nil || len(dump.Cookies) == 0 {
		return ""
	}
	switch dump.Cookies[0] {
	case '[':
		var list []json.RawMessage
		if json.Unmarshal(dump.Cookies, &list) != nil || len(list) == 0 || list[0][0] != '{' {
			return ""
		}
		return parseCookieFromDB(string(dump.Cookies))
	case '"':
		var header string
		if json.Unmarshal(dump.Cookies, &header) != nil || strings.HasPrefix(strings.TrimSpace(header), "{") {
			return ""
		}
		return parseCookieFromDB(header)
	}
	return ""
}

// roundTripper keeps one connection pool per outgoing proxy. A shared pool is
// keyed only by the target host, so a request could leave through the address
// of another account's open connection.
type roundTripper struct {
	mu    sync.Mutex
	pools map[string]*http.Transport
	build func() *http.Transport
}

func (rt *roundTripper) pool(proxy string) *http.Transport {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if t := rt.pools[proxy]; t != nil {
		return t
	}
	if rt.pools == nil {
		rt.pools = map[string]*http.Transport{}
	}
	t := rt.build()
	rt.pools[proxy] = t
	return t
}

func (rt *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	proxy, _ := req.Context().Value(proxyContextKey).(string)
	return rt.pool(strings.TrimSpace(proxy)).RoundTrip(req)
}

// quillbotFrameRequest reports a page Quillbot opens inside its own page, such
// as the browser extension check. The person never sees it.
func quillbotFrameRequest(r *http.Request) bool {
	return r.Header.Get("Sec-Fetch-Dest") == "iframe" || strings.TrimSuffix(r.URL.Path, "/") == "/extension-verify"
}

const framePause = 10 * time.Minute

type frameKey struct {
	accountID int
	path      string
}

// framePauses remembers hidden pages Cloudflare just refused, so they are not
// requested again on every page load.
type framePauses struct {
	mu    sync.Mutex
	until map[frameKey]time.Time
}

var frameChecks = &framePauses{until: map[frameKey]time.Time{}}

func (f *framePauses) pause(accountID int, path string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	now := time.Now()
	for k, t := range f.until {
		if now.After(t) {
			delete(f.until, k)
		}
	}
	f.until[frameKey{accountID, path}] = now.Add(framePause)
}

func (f *framePauses) paused(accountID int, path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return time.Now().Before(f.until[frameKey{accountID, path}])
}

// writeQuillbotBlankFrame answers a hidden page without a reload. The retry
// page would reload in the background and use up the visible page's tries.
func writeQuillbotBlankFrame(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("<!doctype html><title></title>"))
}

// writeQuillbotRetryPage waits longer after every try and stops after five.
// Reloading every few seconds keeps the check active for the whole address.
func writeQuillbotRetryPage(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Loading</title></head><body style="font-family:sans-serif;background:#f7faf7;color:#14221b;display:flex;min-height:100vh;align-items:center;justify-content:center;margin:0;text-align:center"><div><p id="m">Loading Quillbot…</p><button id="b" hidden style="background:#23841e;color:#fff;border:0;border-radius:20px;padding:10px 22px;font-size:15px;cursor:pointer">Try again</button></div><script>(function(){
var K="tm_qb_retry",waits=[5,15,30,60,90],s={n:0,t:0};
try{s=JSON.parse(sessionStorage.getItem(K))||s}catch(e){}
if(Date.now()-s.t>300000)s.n=0;
function save(n){try{sessionStorage.setItem(K,JSON.stringify({n:n,t:Date.now()}));return true}catch(e){return false}}
var b=document.getElementById("b");
b.onclick=function(){save(0);location.reload()};
if(s.n<waits.length&&save(s.n+1)){setTimeout(function(){location.reload()},waits[s.n]*1000);}
else{document.getElementById("m").textContent="Quillbot is busy right now. Please try again in a few minutes.";b.hidden=false;}
})()</script></body></html>`))
}
