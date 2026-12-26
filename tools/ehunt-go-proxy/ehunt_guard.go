package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

var ehuntLocales = map[string]bool{
	"en": true, "cn": true, "tr": true, "de": true, "fr": true, "es": true,
	"it": true, "br": true, "zh-tw": true, "vi": true, "id": true, "lt": true,
}

var ehuntBlockedAccountPaths = []string{
	"/user/logout",
	"/api/auth/logout",
}

// ehuntRemovedAccountPaths are profile destinations hidden from the menu.
// Those URLs stay reachable if opened directly. Logout stays blocked.
var ehuntRemovedAccountPaths = []string{
	"/user/profile",
	"/user/invoices",
	"/user/plans",
	"/pricing",
	"/subscription-management",
	"/my-team",
	"/workspace-api",
	"/shop-authorization",
}

// rewriteEHuntChromeStoreURLs replaces the two official EHunt Chrome Web Store
// links with this host's install pages. Other store IDs stay unchanged.
func rewriteEHuntChromeStoreURLs(body []byte, publicBase string) []byte {
	if len(body) == 0 {
		return body
	}
	base := strings.TrimRight(publicBase, "/")
	type target struct {
		id   string
		dest string
	}
	targets := []target{
		{ehExtRankID, base + "/ext-install-rank"},
		{ehExtTagsID, base + "/ext-install-tags"},
	}
	stop := `]"'\\\s` + "`" + `,);`
	slug := `(?:[^` + stop + `/]+/)?`
	trail := `(?:[?#][^` + stop + `]*)?`
	escStop := `]"'\\\s,);`
	escSlug := `(?:[^` + escStop + `/]+\\/)?`
	escTrail := `(?:[?#][^` + escStop + `]*)?`
	for _, item := range targets {
		patterns := []*regexp.Regexp{
			regexp.MustCompile(`https?://chromewebstore\.google\.com/detail/` + slug + item.id + trail),
			regexp.MustCompile(`https?://chrome\.google\.com/webstore/detail/` + slug + item.id + trail),
			regexp.MustCompile(`https?:\\/\\/chromewebstore\.google\.com\\/detail\\/` + escSlug + item.id + escTrail),
			regexp.MustCompile(`https?:\\/\\/chrome\.google\.com\\/webstore\\/detail\\/` + escSlug + item.id + escTrail),
		}
		escaped := strings.ReplaceAll(item.dest, "/", `\/`)
		for i, re := range patterns {
			repl := item.dest
			if i >= 2 {
				repl = escaped
			}
			body = re.ReplaceAll(body, []byte(repl))
		}
	}
	return body
}

var ehuntDropShippingAnchor = regexp.MustCompile(`(?is)<a\b[^>]*href=["'][^"']*sellercenter\.io[^"']*["'][^>]*>.*?</a>`)

// stripEHuntDropShipping removes the header link that sends the shared EHunt
// session to sellercenter.io. The guard script also deletes it if the SPA
// draws the button again after load.
func stripEHuntDropShipping(body []byte) []byte {
	if len(body) == 0 || !bytes.Contains(body, []byte("sellercenter.io")) {
		return body
	}
	return ehuntDropShippingAnchor.ReplaceAll(body, nil)
}

func ehuntStripLocale(path string) string {
	path = strings.TrimSpace(path)
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	if path == "" {
		return "/"
	}
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	path = strings.TrimSuffix(path, "/")
	if path == "" {
		return "/"
	}
	rest := strings.TrimPrefix(path, "/")
	first, tail, found := strings.Cut(rest, "/")
	if ehuntLocales[strings.ToLower(first)] {
		if !found || tail == "" {
			return "/"
		}
		return "/" + tail
	}
	return path
}

func ehuntAccountControlBlocked(path string) bool {
	path = ehuntStripLocale(path)
	for _, blocked := range ehuntBlockedAccountPaths {
		if path == blocked || strings.HasPrefix(path, blocked+"/") {
			return true
		}
	}
	return false
}

func ehuntPickDisplayUsername(sessionUser, authUser string) string {
	sessionUser = strings.TrimSpace(sessionUser)
	if sessionUser != "" {
		return sessionUser
	}
	authUser = strings.TrimSpace(authUser)
	if authUser == "" || authUser == "public_asset" {
		return ""
	}
	return authUser
}

func ehuntDisplayUsername(r *http.Request, currentUser string) string {
	sessionUser := ""
	if name, err := panelSessionUsername(r); err == nil {
		sessionUser = name
	}
	return ehuntPickDisplayUsername(sessionUser, currentUser)
}

func ehuntHomePath(cfg Config) string {
	home := strings.TrimSpace(cfg.HomePath)
	if home == "" {
		return "/dashboard-v2"
	}
	return home
}

func ehuntRefuseAccountURL(w http.ResponseWriter, r *http.Request, cfg Config) {
	path := r.URL.Path
	if strings.Contains(path, "/api/") {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"code":403,"message":"blocked"}`))
		return
	}
	http.Redirect(w, r, ehuntHomePath(cfg), http.StatusFound)
}

func ehuntRefuseLogout(w http.ResponseWriter, r *http.Request, cfg Config) {
	ehuntRefuseAccountURL(w, r, cfg)
}

func ehuntGuardScript(username, home string) string {
	if strings.TrimSpace(home) == "" {
		home = "/dashboard-v2"
	}
	userJSON, _ := json.Marshal(username)
	homeJSON, _ := json.Marshal(home)
	labels := []string{
		"Profile", "个人中心", "Subscription & account", "訂閱與帳戶", "Gói dịch vụ & tài khoản", "Langganan & akun", "Prenumerata ir paskyra",
		"Etsy Shop", "店铺管理", "店鋪管理", "Cửa hàng Etsy", "Toko Etsy", "Etsy parduotuvė",
		"My Team", "My team", "团队管理", "團隊管理", "Nhóm của tôi", "Tim saya", "Mano komanda",
		"API Workspace", "API workspace", "API 工作台", "Không gian API", "Ruang kerja API", "API darbo sritis",
		"Logout", "退出", "Çıkış yap", "Abmelden", "Déconnexion", "Cerrar sesión", "Esci", "Sair", "登出", "Đăng xuất", "Keluar", "Atsijungti",
		"Pricing", "价格", "價格",
		"DropShipping",
	}
	labelJSON, _ := json.Marshal(labels)
	blockedJSON, _ := json.Marshal(ehuntBlockedAccountPaths)
	removedJSON, _ := json.Marshal(ehuntRemovedAccountPaths)
	return `<script data-ehunt-guard="1">(function(){
  if (window.__ehuntGuard) return;
  window.__ehuntGuard = true;
  var USER = ` + string(userJSON) + `;
  var HOME = ` + string(homeJSON) + `;
  var LABELS = ` + string(labelJSON) + `;
  var BLOCKED = ` + string(blockedJSON) + `;
  var REMOVED = ` + string(removedJSON) + `;
  var RANK = "pmpgnefoilpinnblccjddomajohmbpko";
  var TAGS = "gklpapkocdbjkkhnjbfoggglolmjcpfn";
  var RANK_DEST = "/ext-install-rank";
  var TAGS_DEST = "/ext-install-tags";
  function pathOf(u){
    try { return new URL(u, location.origin).pathname; } catch (e) { return ""; }
  }
  function stripLocale(p){
    p = String(p || "");
    var parts = p.replace(/\/+$/, "").split("/").filter(Boolean);
    var locales = {en:1,cn:1,tr:1,de:1,fr:1,es:1,it:1,br:1,"zh-tw":1,vi:1,id:1,lt:1};
    if (parts.length && locales[parts[0]]) parts.shift();
    return "/" + parts.join("/");
  }
  function pathIn(list, p){
    p = stripLocale(p);
    for (var i = 0; i < list.length; i++) {
      if (p === list[i] || p.indexOf(list[i] + "/") === 0) return true;
    }
    return false;
  }
  function blockedPath(p){ return pathIn(BLOCKED, p); }
  function removedPath(p){ return pathIn(REMOVED, p); }
  function storeDest(u){
    u = String(u || "");
    if (u.indexOf(RANK) !== -1) return RANK_DEST;
    if (u.indexOf(TAGS) !== -1) return TAGS_DEST;
    return "";
  }
  function outboundHit(u){
    return String(u || "").indexOf("sellercenter.io") !== -1;
  }
  function labelHit(text){
    text = String(text || "").replace(/\s+/g, " ").trim();
    for (var i = 0; i < LABELS.length; i++) if (text === LABELS[i]) return true;
    return false;
  }
  function drop(node){
    if (!node || node === document.body || node === document.documentElement) return;
    var row = node.closest("a,button,[role='menuitem'],[role='button'],li");
    (row || node).remove();
  }
  function scrub(){
    if (blockedPath(location.pathname)) {
      location.replace(HOME);
      return;
    }
    document.querySelectorAll("a[href],button,[role='menuitem']").forEach(function(el){
      var href = el.getAttribute("href") || "";
      var dest = storeDest(href) || storeDest(el.href || "");
      if (dest) {
        el.setAttribute("href", dest);
        el.removeAttribute("target");
      }
      if (outboundHit(href) || outboundHit(el.href || "")) drop(el);
      else if (href && (blockedPath(pathOf(href)) || removedPath(pathOf(href)))) drop(el);
      else if (labelHit(el.textContent)) drop(el);
    });
    document.querySelectorAll("span,div,p,a").forEach(function(el){
      if (el.children.length) return;
      if (labelHit(el.textContent)) drop(el);
    });
    if (!USER) return;
    document.querySelectorAll("[title]").forEach(function(el){
      var title = el.getAttribute("title") || "";
      if (title.indexOf("@") !== -1) el.setAttribute("title", USER);
    });
    document.querySelectorAll("span,div,a,p").forEach(function(el){
      if (el.children.length) return;
      var text = String(el.textContent || "").trim();
      if (text.indexOf("@") !== -1 && text.indexOf(" ") === -1) el.textContent = USER;
    });
  }
  var open = window.open;
  window.open = function(u){
    var dest = storeDest(u);
    if (dest) return open.call(window, dest, "_self");
    if (outboundHit(u) || blockedPath(pathOf(u)) || removedPath(pathOf(u))) return null;
    return open.apply(window, arguments);
  };
  document.addEventListener("click", function(e){
    var node = e.target && e.target.closest ? e.target.closest("a,button") : null;
    if (!node) return;
    var href = node.getAttribute("href") || node.href || "";
    var dest = storeDest(href);
    if (dest) {
      e.preventDefault();
      e.stopPropagation();
      location.assign(dest);
      return;
    }
    if (outboundHit(href)) {
      e.preventDefault();
      e.stopPropagation();
      drop(node);
      return;
    }
    if (href && blockedPath(pathOf(href))) {
      e.preventDefault();
      e.stopPropagation();
      location.replace(HOME);
      return;
    }
    if (href && removedPath(pathOf(href))) {
      e.preventDefault();
      e.stopPropagation();
      drop(node);
      return;
    }
    if (labelHit(node.textContent)) {
      e.preventDefault();
      e.stopPropagation();
      drop(node);
    }
  }, true);
  function blockLogoutCall(url){
    return blockedPath(pathOf(url)) && String(pathOf(url)).indexOf("/api/auth/logout") !== -1;
  }
  var fetch0 = window.fetch;
  if (fetch0) {
    window.fetch = function(input, init){
      var url = typeof input === "string" ? input : (input && input.url) || "";
      if (blockLogoutCall(url)) return Promise.resolve(new Response('{"code":403,"message":"blocked"}', {status:403, headers:{"Content-Type":"application/json"}}));
      return fetch0.apply(this, arguments);
    };
  }
  var xo = XMLHttpRequest.prototype.open;
  XMLHttpRequest.prototype.open = function(method, url){
    this.__ehuntBlock = blockLogoutCall(url);
    return xo.apply(this, arguments);
  };
  var xs = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.send = function(){
    if (this.__ehuntBlock) {
      try { this.abort(); } catch (e) {}
      return;
    }
    return xs.apply(this, arguments);
  };
  scrub();
  try { new MutationObserver(scrub).observe(document.documentElement, {childList:true, subtree:true, characterData:true}); } catch (e) {}
})();</script>`
}
