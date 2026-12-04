package main

import (
	"log"
	"net/http"
	"os"
	"strings"

	"recloud.dev/cdncache"
)

func loadLocalCookieAccount() ToolAccount {
	body, err := os.ReadFile("cookie.json")
	if err != nil || len(strings.TrimSpace(string(body))) == 0 {
		log.Printf("[LOCAL] cookie.json missing/empty: %v", err)
		return ToolAccount{ID: 1, Name: "Local", Cookie: ""}
	}
	return ToolAccount{
		ID:     1,
		Name:   "Local",
		Cookie: parseCookieFromDB(string(body)),
	}
}

func main() {
	cfg := loadConfig()
	if usesPanelAccountMode(cfg) {
		ensureRecloudSite(cfg)
	}
	cdncache.ImmutablePrefixes = []string{"/__static__/", "/static-semrush-com/"}
	cdncache.StartSweep()
	mux := http.NewServeMux()
	mux.HandleFunc("/", handle)
	addr := ":" + strings.TrimSpace(cfg.Port)
	if addr == ":" {
		addr = ":6310"
	}
	log.Printf("[NXAUD2] listening %s host=%s target=%s", addr, cfg.PublicHost, cfg.TargetURL)
	log.Fatal(http.ListenAndServe(addr, mux))
}


// isPanelPublicAsset covers browser fetches that often omit cookies
// (PWA manifest, favicons). Without this, panel returns 403 access_denied
// while local bypass_auth looks fine.
func isPanelPublicAsset(r *http.Request) bool {
	dest := strings.ToLower(strings.TrimSpace(r.Header.Get("Sec-Fetch-Dest")))
	switch dest {
	case "manifest", "image", "favicon":
		return true
	}
	p := strings.ToLower(r.URL.Path)
	if strings.HasPrefix(p, "/_static/") || strings.HasPrefix(p, "/favicon") {
		return true
	}
	if strings.HasSuffix(p, ".webmanifest") || strings.Contains(p, "__manifest") {
		return true
	}
	return false
}

func handle(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	switch r.URL.Path {
	case "/access":
		if usesPanelAccountMode(cfg) {
			servePanelAccess(w, r, cfg)
			return
		}
	case "/api/device-bind":
		deviceBindHandler(w, r)
		return
	case "/tm-device-sw.js":
		serveDeviceSW(w, r)
		return
	case "/__tm_access_denied":
		renderAccessDeniedPage(w, cfg)
		return
	}
	publicAsset := isPanelPublicAsset(r)
	if usesPanelAccountMode(cfg) && !publicAsset {
		if _, err := panelSessionUsername(r); err != nil {
			hasSess := sessionTokenFromRequest(r) != ""
			log.Printf("[REQ] %s %s dest=%s sess=%v → 403 access_denied", r.Method, r.URL.Path, r.Header.Get("Sec-Fetch-Dest"), hasSess)
			if isDocumentNavigation(r) || strings.Contains(r.Header.Get("Accept"), "text/html") {
				renderAccessDeniedPage(w, cfg)
			} else {
				w.Header().Set("Content-Type", "application/json")
				w.Header().Set("Cache-Control", "no-store")
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"error":"access_denied"}`))
			}
			return
		}
		if rejectPanelDevice(w, r, cfg) {
			return
		}
	}
	token := sessionTokenFromRequest(r)
	var acc ToolAccount
	if usesPanelAccountMode(cfg) {
		var err error
		if publicAsset && token == "" {
			// <link rel="manifest"> often omits cookies; still proxy with site cookie.
			acc, err = claimPanelAccount(cfg)
		} else {
			acc, err = loadPanelSessionAccount(cfg, token)
		}
		if err != nil {
			log.Printf("[PANEL] account load failed path=%s err=%v", r.URL.Path, err)
			renderNoActiveAccountsPage(w, cfg)
			return
		}
	} else {
		acc = loadLocalCookieAccount()
	}
	// Bounce "/" → home_path (analytics overview). Loop guard in homeRedirectLoop
	// stops analytics → / when the upstream session is dead.
	if r.Method == http.MethodGet && (r.URL.Path == "/" || r.URL.Path == "") {
		home := strings.TrimSpace(cfg.HomePath)
		if home != "" && home != "/" {
			http.Redirect(w, r, home, http.StatusFound)
			return
		}
	}
	if isLogoutPath(r.URL.Path) {
		switched, _ := noteLogout(cfg, r, acc, token, "logout")
		if switched && cfg.HomePath != "" {
			http.Redirect(w, r, cfg.HomePath, http.StatusFound)
			return
		}
		renderLoggedOutPage(w, cfg)
		return
	}
	proxyUpstream(w, r, cfg, acc)
}
