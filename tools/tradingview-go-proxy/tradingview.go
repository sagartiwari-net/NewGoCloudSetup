package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// TradingView is many hosts behind one login: pages on www, prices over WebSocket
// on data/prodata, and about 30 API hosts. www is served from our root, every
// other *.tradingview.com host from /ext-host/<host>/, so the account cookie is
// only ever added here and never reaches the browser.
const tradingViewDomain = "tradingview.com"

// Account, security, billing, referral, support and publishing pages of the shared account.
var tradingViewBlockedPrefixes = []string{
	"/accounts", "/settings", "/pricing", "/gopro", "/checkout", "/payment", "/payments", "/billing", "/cart",
	"/share-your-love", "/support", "/ext-host/pine-facade.tradingview.com/pine-facade/publish",
	"/trading-journal/plaid", "/ext-host/portfolio.tradingview.com/plaid",
}

var (
	tradingViewMainHost = regexp.MustCompile(`^(?:www\.|[a-z]{2}\.)?tradingview\.com$`)
	tradingViewMainURL  = regexp.MustCompile(`https?:(\\?/\\?/)(?:www\.|[a-z]{2}\.)?tradingview\.com\b`)
	// The page switches live broker trading on through this list.
	tradingViewBrokerFeatures = regexp.MustCompile(`concat\(\s*\[[^\]]*"real_brokers"[^\]]*\]`)
	tradingViewGuestPage      = regexp.MustCompile(`var is_authenticated = false;`)
	tradingViewAPIHost        = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)*\.tradingview\.com$`)
	tradingViewSmsEmail       = regexp.MustCompile(`"sms_email":\s*"[^"]*"`)
	headOpenTag               = regexp.MustCompile(`(?i)<head[^>]*>`)
)

// Buttons that lead to brokers, billing, publishing or private messages, and the
// name and photo of the shared account.
const tradingViewHideCSS = `#header-toolbar-trade-desktop,[data-qa-id="trade-button"],[data-qa-id~="upgrade-button"],` +
	`[class*="pill-"]:has([data-qa-id="trade-button"],[data-qa-id~="upgrade-button"]),` +
	`[data-qa-id="main-menu-user-menu-item"],[data-qa-id="main-menu-sign-out-item"],` +
	`[data-name="header-user-menu-profile"],[data-name="header-user-menu-profile-settings"],[data-name="header-user-menu-referred-friends"],[data-name="header-user-menu-sign-out"],` +
	`[data-qa-id="header-user-menu-profile"],[data-qa-id="header-user-menu-profile-settings"],[data-qa-id="header-user-menu-referred-friends"],[data-qa-id="header-user-menu-sign-out"],` +
	`.tv-header__invite-friends-button,.tv-header__offer-button,a[href*="/share-your-love/"],a[href*="/pricing/"],a[href*="/gopro/"],` +
	`[data-name="chats-button"],#header-toolbar-publish-desktop,[data-name="publish-button"],[data-qa-id="publish-button"],[data-qa-id="publish-script"],[aria-label="Share your idea with the trade community"]{display:none!important}` +
	`.tv-header__user-menu-button-userpic,[data-qa-id="main-menu-button"] img[class*="userPic"]{content:url("data:image/svg+xml,%3Csvg xmlns='http://www.w3.org/2000/svg' viewBox='0 0 28 28' fill='none' stroke='%23787b86' stroke-width='2'%3E%3Cpath d='M7 9h14M7 14h14M7 19h14'/%3E%3C/svg%3E")!important}`

// tradingViewUpstream maps a request path to the official host and escaped path.
func tradingViewUpstream(escapedPath string) (host, path string, ok bool) {
	rest, isExt := strings.CutPrefix(escapedPath, "/ext-host/")
	if !isExt {
		return "www." + tradingViewDomain, escapedPath, true
	}
	host, path, _ = strings.Cut(rest, "/")
	host = strings.ToLower(host)
	// www and its language hosts are only served from the root, where the blocked pages are checked.
	if !tradingViewAPIHost.MatchString(host) || tradingViewMainHost.MatchString(host) {
		return "", "", false
	}
	return host, "/" + path, true
}

// isTradingViewOffers matches the list of renewal and discount offers. They are for
// the account owner, so customers get an empty list and no "Wait, don't go" popup.
func isTradingViewOffers(path string) bool {
	return strings.TrimSuffix(path, "/") == "/api/v1/offers"
}

func isWebSocketRequest(r *http.Request) bool {
	return strings.EqualFold(r.Header.Get("Upgrade"), "websocket")
}

// Browsers cannot add our device headers to a WebSocket or an EventSource. Both
// still need the session cookie.
func isLiveStream(r *http.Request) bool {
	return isWebSocketRequest(r) || strings.HasPrefix(r.Header.Get("Accept"), "text/event-stream")
}

func tradingViewJSON(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "message": message})
}

// prepareTradingViewHTML points page links at our host and removes broker trading.
func prepareTradingViewHTML(body []byte, publicBase string) []byte {
	scheme, host, _ := strings.Cut(publicBase, "://")
	body = tradingViewMainURL.ReplaceAll(body, []byte(scheme+":${1}"+host))
	body = tradingViewSmsEmail.ReplaceAll(body, []byte(`"sms_email":""`))
	return tradingViewBrokerFeatures.ReplaceAll(body, []byte("concat([]"))
}

func proxyHandler(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	path := r.URL.Path
	isPage := isDocumentNavigation(r)

	currentUser, authErr := getAuthenticatedUser(r, cfg)
	if authErr != nil {
		if path != "/favicon.ico" {
			log.Printf("[AUTH] denied path=%s host=%s err=%v", path, r.Host, authErr)
		}
		if isPage {
			renderAccessDeniedPage(w, cfg)
		} else {
			tradingViewJSON(w, http.StatusUnauthorized, "unauthorized", "Please log in via the member area.")
		}
		return
	}
	if isTradingViewOffers(path) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = io.WriteString(w, "{}")
		return
	}
	if path == "/__tm_contact_admin" {
		writeTradingViewContactAdmin(w, cfg)
		return
	}
	if path == "/" {
		http.Redirect(w, r, cfg.HomePath, http.StatusFound)
		return
	}

	host, upPath, ok := tradingViewUpstream(r.URL.EscapedPath())
	if !ok {
		http.Error(w, "Forbidden host", http.StatusForbidden)
		return
	}
	signIn := usesPanelAccountMode(cfg) && tradingViewLogoutPath(path)
	if !signIn && (isBlockedPath(path, cfg) || isBlockedPath(path, Config{BlockedPrefixes: tradingViewBlockedPrefixes})) {
		log.Printf("[BLOCK] user=%s path=%s", currentUser, path)
		if isPage {
			http.Redirect(w, r, cfg.HomePath, http.StatusFound)
		} else {
			tradingViewJSON(w, http.StatusForbidden, "blocked", "This page is not available here.")
		}
		return
	}

	// Account of this session
	sessionToken := ""
	if c, err := r.Cookie("ct_session"); err == nil {
		sessionToken = c.Value
	}
	var acc ToolAccount
	if usesPanelAccountMode(cfg) {
		if rejectPanelDevice(w, r, cfg) {
			return
		}
		var err error
		if acc, err = loadPanelSessionAccount(cfg, sessionToken); err != nil {
			log.Printf("[PANEL] mapped account unavailable: %v", err)
			renderNoActiveAccountsPage(w, cfg)
			return
		}
	} else {
		cookie, err := loadParsedCookieFile(cfg.CookieFile)
		if err != nil {
			renderNoActiveAccountsPage(w, cfg)
			return
		}
		acc = ToolAccount{ID: 1, Name: "Local", Cookie: cookie, UserAgent: cfg.UserAgent}
	}
	if signIn {
		if isPage {
			serveTradingViewLogout(w, r, cfg, acc, sessionToken, "logged_out", "")
		} else {
			tradingViewJSON(w, http.StatusForbidden, "blocked", "This page is not available here.")
		}
		return
	}

	publicScheme := cfg.PublicScheme
	if fwd := r.Header.Get("X-Forwarded-Proto"); fwd == "https" {
		publicScheme = "https"
	}
	publicHost := tenantPublicHost(r, cfg)
	if publicHost == "" {
		publicHost = r.Host
	}
	publicBase := publicScheme + "://" + publicHost
	cookie := parseCookieFromDB(acc.Cookie)
	ua := acc.UserAgent
	if ua == "" {
		ua = cfg.UserAgent
	}

	if isWebSocketRequest(r) {
		up := url.URL{Scheme: "https", Host: host, RawQuery: r.URL.RawQuery}
		if p, err := url.PathUnescape(upPath); err == nil {
			up.Path, up.RawPath = p, upPath
		}
		proxyWebSocket(w, r, up, cookie, ua, cfg, acc.Proxy)
		return
	}

	target := "https://" + host + upPath
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	var body io.Reader
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		body = r.Body
	}
	req, err := http.NewRequestWithContext(context.WithValue(r.Context(), proxyContextKey, acc.Proxy), r.Method, target, body)
	if err != nil {
		http.Error(w, "Bad request", http.StatusBadRequest)
		return
	}
	for k, vv := range r.Header {
		switch kl := strings.ToLower(k); {
		case kl == "cookie", kl == "host", kl == "accept-encoding", kl == "connection", kl == "content-length",
			kl == "transfer-encoding", kl == "x-real-ip", kl == "origin", kl == "referer",
			strings.HasPrefix(kl, "x-forwarded-"), strings.HasPrefix(kl, "x-device-"), strings.HasPrefix(kl, "cf-"):
			continue
		}
		req.Header[k] = vv
	}
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	req.Header.Set("User-Agent", ua)
	if cookie != "" {
		req.Header.Set("Cookie", cookie)
	}
	// Calls to the API hosts are cross-site on the real page, so they always carry an Origin.
	if host != "www.tradingview.com" || r.Header.Get("Origin") != "" || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		req.Header.Set("Origin", cfg.TargetURL)
	}
	req.Header.Set("Referer", cfg.TargetURL+"/")
	if ref, err := url.Parse(r.Header.Get("Referer")); err == nil && ref.Host != "" && !strings.HasPrefix(ref.Path, "/access") {
		req.Header.Set("Referer", cfg.TargetURL+ref.EscapedPath())
	}
	if req.Method != http.MethodGet && req.Method != http.MethodHead {
		ensureTradingViewCsrf(req, cookie)
	}

	resp, err := doUpstreamWith429Retry(req, cookie)
	if err != nil {
		if r.Context().Err() != nil {
			return // the browser left
		}
		log.Printf("[PROXY] host=%s path=%s failed: %v", host, upPath, err)
		if strings.Contains(err.Error(), "proxy dial") {
			renderProxyProblem(w, r)
			return
		}
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		log.Printf("[UPSTREAM] %d %s host=%s path=%s", resp.StatusCode, r.Method, host, upPath)
	}

	for k, vv := range resp.Header {
		switch kl := strings.ToLower(k); {
		case kl == "set-cookie", kl == "link", kl == "content-length", kl == "content-encoding", kl == "transfer-encoding", kl == "connection",
			kl == "strict-transport-security", kl == "alt-svc", kl == "x-frame-options",
			strings.HasPrefix(kl, "content-security-policy"), strings.HasPrefix(kl, "access-control-"):
			continue
		case kl == "location":
			w.Header().Set(k, tradingViewLocation(resp.Header.Get(k), publicBase))
			continue
		}
		w.Header()[k] = vv
	}

	if strings.Contains(resp.Header.Get("Content-Type"), "text/html") {
		html, err := decompressBody(resp)
		if err != nil {
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}
		if isPage && usesPanelAccountMode(cfg) && resp.StatusCode == http.StatusOK && tradingViewGuestPage.Match(html) {
			log.Printf("[LB] signed-out page path=%s account=%s", path, acc.Name)
			serveTradingViewLogout(w, r, cfg, acc, sessionToken, "session_expired", publicBase)
			return
		}
		html = prepareTradingViewHTML(html, publicBase)
		if loc := headOpenTag.FindIndex(html); loc != nil {
			inject := tradingViewPageScript() + "<style>" + tradingViewHideCSS + "</style>"
			if cfg.InjectCSS != "" {
				inject += "<style>" + cfg.InjectCSS + "</style>"
			}
			html = append(html[:loc[1]:loc[1]], append([]byte(inject), html[loc[1]:]...)...)
			if usesPanelAccountMode(cfg) {
				html = injectDeviceHTML(html)
			}
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Del("Expires")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(html)
		return
	}

	// Answers belong to the shared account, so a browser must not keep them for the next one.
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Del("Expires")
	if ce := resp.Header.Get("Content-Encoding"); ce != "" {
		w.Header().Set("Content-Encoding", ce)
	}
	live := isSSEResponse(resp.Header.Get("Content-Type"))
	if live {
		w.Header().Set("X-Accel-Buffering", "no")
		_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})
	}
	w.WriteHeader(resp.StatusCode)
	copyFlushing(w, resp.Body, live)
}

func copyFlushing(w http.ResponseWriter, src io.Reader, live bool) {
	if !live {
		_, _ = io.Copy(w, src)
		return
	}
	rc := http.NewResponseController(w)
	buf := make([]byte, 16*1024)
	for {
		n, err := src.Read(buf)
		if n > 0 {
			if _, werr := w.Write(buf[:n]); werr != nil {
				return
			}
			_ = rc.Flush()
		}
		if err != nil {
			return
		}
	}
}

// tradingViewLocation keeps redirects on our host.
func tradingViewLocation(loc, publicBase string) string {
	u, err := url.Parse(loc)
	if err != nil || u.Host == "" {
		return loc
	}
	host := strings.ToLower(u.Hostname())
	rest := u.RequestURI()
	if u.Fragment != "" {
		rest += "#" + u.EscapedFragment()
	}
	switch {
	case tradingViewMainHost.MatchString(host):
		return publicBase + rest
	case strings.HasSuffix(host, "."+tradingViewDomain):
		return publicBase + "/ext-host/" + host + rest
	}
	return loc
}

// tradingViewPageScript runs before TradingView's own code and sends its API,
// WebSocket and link addresses through our host.
func tradingViewPageScript() string {
	return fmt.Sprintf(`<script data-tm-tv>(function(){
  var O = location.origin;
  // Orders must never be placed from the shared account.
  window.__initialDisabledFeaturesets = ["real_brokers", "broker_button", "buy_sell_buttons", "quick_trading_panel", "order_panel", "mobile_trading", "trading_account_manager"];
  // Public files and usage counters: no login needed, they stay on the official host.
  var DIRECT = /^(static|s|s3|s3-[a-z0-9-]+|telemetry|snowplow-[a-z0-9-]+)\.tradingview\.com$/;
  var MAIN = /^(www\.|[a-z]{2}\.)?tradingview\.com$/;
  function map(u) {
    var p;
    try { p = new URL(String(u), document.baseURI); } catch (e) { return u; }
    var h = p.hostname;
    if (!/(^|\.)tradingview\.com$/.test(h) || DIRECT.test(h)) return u;
    var base = /^ws/.test(p.protocol) ? O.replace(/^http/, "ws") : O;
    return base + (MAIN.test(h) ? "" : "/ext-host/" + h) + p.pathname + p.search + p.hash;
  }
  function ours(u) { try { return new URL(String(u), document.baseURI).origin === O; } catch (e) { return false; } }
  function device() {
    try { return { fp: localStorage.getItem("tm_device_fp") || "", proof: localStorage.getItem(%q) || "" }; } catch (e) { return { fp: "", proof: "" }; }
  }
  var f0 = window.fetch;
  window.fetch = function (input, init) {
    var isReq = input instanceof Request, url = isReq ? input.url : String(input), next = map(url);
    if (!ours(next)) return f0.call(this, input, init);
    var d = device(), h = new Headers((init && init.headers) || (isReq ? input.headers : undefined));
    if (d.fp && !h.has("X-Device-Fp")) h.set("X-Device-Fp", d.fp);
    if (d.proof && !h.has("X-Device-Proof")) h.set("X-Device-Proof", d.proof);
    var opt = Object.assign({}, init, { headers: h, credentials: "same-origin" });
    if (opt.mode === "no-cors") delete opt.mode;
    if (!isReq) return f0.call(this, next, opt);
    if (next === url) return f0.call(this, input, opt);
    var self = this, method = opt.method || input.method;
    var body = /^(GET|HEAD)$/i.test(method) || opt.body !== undefined ? Promise.resolve() : input.clone().arrayBuffer();
    return body.then(function (b) {
      opt.method = method;
      if (b) opt.body = b;
      if (!opt.signal) opt.signal = input.signal;
      return f0.call(self, next, opt);
    });
  };
  // A beacon cannot carry the device headers, so saves made while leaving go out as a keepalive fetch.
  var beacon0 = navigator.sendBeacon;
  if (beacon0) navigator.sendBeacon = function (u, data) {
    if (!ours(map(u))) return beacon0.call(navigator, u, data);
    window.fetch(u, { method: "POST", body: data, keepalive: true }).catch(function () {});
    return true;
  };
  var X = XMLHttpRequest.prototype, open0 = X.open, send0 = X.send;
  X.open = function (m, u) {
    var a = Array.prototype.slice.call(arguments);
    a[1] = map(u);
    this.__tvOurs = ours(a[1]);
    return open0.apply(this, a);
  };
  X.send = function () {
    if (this.__tvOurs) {
      var d = device();
      try { if (d.fp) this.setRequestHeader("X-Device-Fp", d.fp); if (d.proof) this.setRequestHeader("X-Device-Proof", d.proof); } catch (e) {}
    }
    return send0.apply(this, arguments);
  };
  ["WebSocket", "EventSource"].forEach(function (name) {
    var C = window[name];
    if (C) window[name] = new Proxy(C, { construct: function (T, a) { a = a.slice(); a[0] = map(a[0]); return new T(...a); } });
  });
  // Background workers (Pine editor) have their own fetch and XHR, so they get the same rules.
  function workerSetup(O, d) {
    function map(u) {
      var p;
      try { p = new URL(String(u), self.location.origin === "null" ? O : self.location.origin); } catch (e) { return u; }
      if (!/(^|\.)tradingview\.com$/.test(p.hostname) || /^(static|s|s3|s3-[a-z0-9-]+|telemetry|snowplow-[a-z0-9-]+)\.tradingview\.com$/.test(p.hostname)) return u;
      return O + (/^(www\.|[a-z]{2}\.)?tradingview\.com$/.test(p.hostname) ? "" : "/ext-host/" + p.hostname) + p.pathname + p.search;
    }
    var f0 = self.fetch, X = self.XMLHttpRequest && self.XMLHttpRequest.prototype;
    self.fetch = function (input, init) {
      var isReq = input instanceof Request, url = isReq ? input.url : String(input), next = map(url);
      if (String(next).indexOf(O + "/") !== 0) return f0.call(self, input, init);
      var h = new Headers((init && init.headers) || (isReq ? input.headers : undefined));
      if (d.fp) h.set("X-Device-Fp", d.fp);
      if (d.proof) h.set("X-Device-Proof", d.proof);
      var opt = Object.assign({}, init, { headers: h, credentials: "same-origin" });
      if (!isReq) return f0.call(self, next, opt);
      opt.method = opt.method || input.method;
      if (/^(GET|HEAD)$/i.test(opt.method) || opt.body !== undefined) return f0.call(self, next, opt);
      return input.clone().arrayBuffer().then(function (b) { opt.body = b; return f0.call(self, next, opt); });
    };
    if (!X) return;
    var open0 = X.open, send0 = X.send;
    X.open = function (m, u) {
      var a = Array.prototype.slice.call(arguments);
      a[1] = map(u);
      this.__tvOurs = String(a[1]).indexOf(O + "/") === 0;
      return open0.apply(this, a);
    };
    X.send = function () {
      if (this.__tvOurs) {
        if (d.fp) this.setRequestHeader("X-Device-Fp", d.fp);
        if (d.proof) this.setRequestHeader("X-Device-Proof", d.proof);
      }
      return send0.apply(this, arguments);
    };
  }
  var W0 = window.Worker;
  if (W0) window.Worker = new Proxy(W0, { construct: function (T, a) {
    a = a.slice();
    try {
      if (/^blob:/.test(String(a[0]))) {
        var x = new XMLHttpRequest();
        open0.call(x, "GET", String(a[0]), false);
        send0.call(x);
        var code = "(" + workerSetup + ")(" + JSON.stringify(O) + "," + JSON.stringify(device()) + ");\n" + x.responseText;
        a[0] = URL.createObjectURL(new Blob([code], { type: "text/javascript" }));
      }
    } catch (e) {}
    return new T(...a);
  } });
  var open1 = window.open;
  window.open = function (u) {
    var a = Array.prototype.slice.call(arguments);
    if (u) a[0] = map(u);
    return open1.apply(window, a);
  };
  document.addEventListener("click", function (e) {
    var a = e.target && e.target.closest && e.target.closest("a[href]");
    if (a && a.href) { var n = map(a.href); if (n !== a.href) a.href = n; }
  }, true);
})();</script>`, deviceProofKey)
}
