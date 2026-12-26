package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// ehuntResponseLoggedOut reports an EHunt API body that means the mapped
// cookie is no longer signed in. The tool answers HTTP 200 with code 10001
// for both "No Valid Token" and "Single device login, forced offline".
func ehuntResponseLoggedOut(body []byte) bool {
	if ehuntBodyForcedOffline(body) {
		return true
	}
	var payload struct {
		Data struct {
			IsLogin *bool  `json:"is_login"`
			Token   string `json:"token"`
		} `json:"data"`
	}
	if json.Unmarshal(bytes.TrimSpace(body), &payload) != nil || payload.Data.IsLogin == nil {
		return false
	}
	return !*payload.Data.IsLogin
}

func ehuntAccountCookieLoggedOut(accountCookie string) bool {
	return cookieHeaderValue(accountCookie, "token") == ""
}

func ehuntSessionLoggedOut(accountCookie, targetURL string) bool {
	if ehuntAccountCookieLoggedOut(accountCookie) {
		return true
	}
	return ehuntUpstreamForcedOffline(accountCookie, targetURL)
}

func ehuntShouldSwitchLoggedOutAccount(loggedOut bool) bool {
	return loggedOut
}

func ehuntLogoutExpiredNotice(accountName string) (heading, message, badge string) {
	name := strings.TrimSpace(accountName)
	if name == "" {
		return "No mapped account", "No EHunt account is mapped to this site. Add a mapped account in the panel, then open the tool again from the access link.", "Mapped account missing"
	}
	return "EHunt cookie expired", "Update the EHunt cookie for this site in the panel (mapped account: " + name + "). Capture a fresh cookie while browsing through the same proxy as this account, then reopen from the access link.", "Update the mapped cookie"
}

func ehuntOtherActiveAccountExists(cfg Config, activeID int) bool {
	if cfg.WebsiteID <= 0 || activeID <= 0 {
		return false
	}
	db, err := openPanelDB(cfg)
	if err != nil {
		return true
	}
	var id int
	err = db.QueryRow(`SELECT a.id FROM accounts a WHERE a.website_id = ? AND a.status = 'active' AND a.cookie != '' AND a.id != ? LIMIT 1`, cfg.WebsiteID, activeID).Scan(&id)
	if err != nil {
		return false
	}
	return id > 0
}

func ehuntLogoutWatchScript(home string) string {
	if strings.TrimSpace(home) == "" {
		home = "/dashboard-v2"
	}
	homeJSON, _ := json.Marshal(home)
	return `<script data-ehunt-logout="1">(function(){
  if (window.__ehuntLogoutWatch) return;
  window.__ehuntLogoutWatch = true;
  var HOME = ` + string(homeJSON) + `;
  var switching = false;
  function loggedOut(text){
    try {
      var data = JSON.parse(String(text || ""));
      return data && Number(data.code) === 10001;
    } catch (e) { return false; }
  }
  function goSwitch(){
    if (switching) return;
    switching = true;
    var here = location.pathname + location.search;
    location.replace("/__ehunt_switch?location=" + encodeURIComponent(here || HOME));
  }
  var rawFetch = window.fetch;
  if (rawFetch) {
    window.fetch = function(){
      return rawFetch.apply(this, arguments).then(function(res){
        try {
          res.clone().text().then(function(text){ if (loggedOut(text)) goSwitch(); });
        } catch (e) {}
        return res;
      });
    };
  }
  var send = XMLHttpRequest.prototype.send;
  XMLHttpRequest.prototype.send = function(){
    this.addEventListener("load", function(){
      try { if (loggedOut(this.responseText)) goSwitch(); } catch (e) {}
    });
    return send.apply(this, arguments);
  };
})();</script>`
}

var (
	ehuntLogoutMu   sync.Mutex
	ehuntLogoutLast = map[string]time.Time{}
	ehuntLocalPins  sync.Map
)

func ehuntLogoutCooldownOK(sessionToken string) bool {
	ehuntLogoutMu.Lock()
	defer ehuntLogoutMu.Unlock()
	if sessionToken == "" {
		sessionToken = "anonymous"
	}
	if last, ok := ehuntLogoutLast[sessionToken]; ok && time.Since(last) < 15*time.Second {
		return false
	}
	ehuntLogoutLast[sessionToken] = time.Now()
	return true
}

func ehuntPinLocalAccount(sessionToken string, accountID int) {
	if strings.TrimSpace(sessionToken) == "" || accountID <= 0 {
		return
	}
	ehuntLocalPins.Store(sessionToken, accountID)
}

func ehuntPinnedLocalAccountID(sessionToken string) int {
	raw, ok := ehuntLocalPins.Load(sessionToken)
	if !ok {
		return 0
	}
	id, _ := raw.(int)
	return id
}

func loadPanelAccountByID(cfg Config, accountID, websiteID int) (ToolAccount, error) {
	db, err := openPanelDB(cfg)
	if err != nil {
		return ToolAccount{}, err
	}
	if websiteID <= 0 {
		websiteID = cfg.WebsiteID
	}
	return scanPanelAccount(db.QueryRow(panelAccountSelect+`
		WHERE a.id = ? AND a.website_id = ? AND a.status = 'active' AND a.cookie != ''`, accountID, websiteID))
}

func ehuntSwitchLoggedOutAccount(cfg Config, sessionToken string, activeAcc ToolAccount, username, reason string) (ToolAccount, error) {
	if cfg.WebsiteID > 0 {
		next, err := ehuntSwitchAccountOnWebsite(cfg, sessionToken, activeAcc, username, reason)
		if err == nil {
			ehuntPinLocalAccount(sessionToken, next.ID)
		}
		return next, err
	}
	next, err := panelSwitchAccount(cfg, sessionToken, activeAcc.ID, activeAcc.Name, username, reason)
	if err == nil {
		ehuntPinLocalAccount(sessionToken, next.ID)
	}
	return next, err
}

func ehuntSwitchAccountOnWebsite(cfg Config, sessionToken string, activeAcc ToolAccount, username, reason string) (ToolAccount, error) {
	panelPickMu.Lock()
	defer panelPickMu.Unlock()
	db, err := openPanelDB(cfg)
	if err != nil {
		return ToolAccount{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	next, err := scanPanelAccount(db.QueryRow(panelAccountSelect+`
		WHERE a.website_id = ? AND a.status = 'active' AND a.cookie != '' AND a.id != ?
		`+panelNewestCookieOrder+` LIMIT 1`, cfg.WebsiteID, activeAcc.ID))
	if activeAcc.ID > 0 {
		_, _ = db.Exec(`UPDATE accounts SET failure_count=failure_count+1 WHERE id=?`, activeAcc.ID)
	}
	if err != nil {
		tmRecordSwitchLogout(db, cfg.WebsiteID, username, activeAcc.Name, "(none)", "no_other_active:"+reason)
		return ToolAccount{}, fmt.Errorf("no other active account")
	}
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, next.ID)
	if sessionToken != "" {
		_, _ = db.Exec(`UPDATE live_sessions SET assigned_account_id=? WHERE session_token=?`, next.ID, sessionToken)
	}
	tmRecordSwitchLogout(db, cfg.WebsiteID, username, activeAcc.Name, next.Name, reason)
	log.Printf("[LB] switched '%s' (ID:%d) -> '%s' (ID:%d) reason=%s", activeAcc.Name, activeAcc.ID, next.Name, next.ID, reason)
	return next, nil
}

func ehuntSafeReturn(raw, home string) string {
	return h10SafeReturn(raw, home)
}

func serveEHuntLogoutSwitch(w http.ResponseWriter, r *http.Request, cfg Config, sessionToken, username string, activeAcc ToolAccount, reason string) {
	home := ehuntHomePath(cfg)
	home = ehuntSafeReturn(r.URL.Query().Get("location"), home)
	if qReason := strings.TrimSpace(r.URL.Query().Get("reason")); qReason != "" {
		reason = qReason
	}
	cookie := parseCookieFromDB(activeAcc.Cookie)
	loggedOut := cookie != "" && ehuntSessionLoggedOut(cookie, cfg.TargetURL)
	clearEHuntBrowserAuthCookies(w, strings.EqualFold(cfg.PublicScheme, "https"), r.Host)
	if !ehuntShouldSwitchLoggedOutAccount(loggedOut) {
		http.Redirect(w, r, home, http.StatusFound)
		return
	}
	heading := "Switching account"
	message := "This EHunt account signed out. Trying the next available account."
	badge := "Checking the next account"
	delay := 1200
	switched := false
	expired := false
	if ehuntLogoutCooldownOK(sessionToken) {
		next, err := ehuntSwitchLoggedOutAccount(cfg, sessionToken, activeAcc, username, reason)
		if err != nil {
			heading, message, badge = ehuntLogoutExpiredNotice(activeAcc.Name)
			delay = 0
			expired = true
			log.Printf("[FAILOVER] ehunt logout user=%s account=%s (ID:%d) reason=%s no other account: %v",
				username, activeAcc.Name, activeAcc.ID, reason, err)
		} else {
			switched = true
			log.Printf("[FAILOVER] ehunt logout user=%s %s (ID:%d) -> %s (ID:%d) reason=%s",
				username, activeAcc.Name, activeAcc.ID, next.Name, next.ID, reason)
		}
	} else if !ehuntOtherActiveAccountExists(cfg, activeAcc.ID) {
		heading, message, badge = ehuntLogoutExpiredNotice(activeAcc.Name)
		delay = 0
		expired = true
		log.Printf("[FAILOVER] ehunt cooldown user=%s account=%s reason=%s no other account", username, activeAcc.Name, reason)
	} else {
		heading = "EHunt account signed out"
		message = "This account is still signed out. Trying the next available account."
		delay = 4000
		log.Printf("[FAILOVER] ehunt cooldown user=%s account=%s reason=%s", username, activeAcc.Name, reason)
	}
	redirectTo := home
	footer := "This page continues automatically"
	if expired {
		footer = "Paste a fresh cookie in this site's mapped account, then open again from the panel"
		redirectTo = ""
	}
	if !switched && delay > 0 {
		// Stay on the switch page while the dead session is still assigned.
		// Sending the browser home would reopen the same logged-out account.
		redirectTo = "/__ehunt_switch?location=" + home
	}
	writeLightCard(w, http.StatusOK, lightCard{
		Title:      heading,
		Heading:    heading,
		Message:    html.EscapeString(message),
		Badge:      badge,
		Footer:     footer,
		Spin:       switched || delay > 0,
		Redirect:   redirectTo,
		RedirectMS: delay,
	})
}

func ehuntMaybeSwitchLoggedOutAPI(cfg Config, sessionToken, username string, activeAcc ToolAccount, body []byte) {
	if !ehuntResponseLoggedOut(body) || activeAcc.ID <= 0 {
		return
	}
	if !ehuntLogoutCooldownOK(sessionToken) {
		return
	}
	next, err := ehuntSwitchLoggedOutAccount(cfg, sessionToken, activeAcc, username, "ehunt_api_logged_out")
	if err != nil {
		log.Printf("[FAILOVER] ehunt api logout user=%s account=%s (ID:%d) no other account: %v",
			username, activeAcc.Name, activeAcc.ID, err)
		return
	}
	log.Printf("[FAILOVER] ehunt api logout user=%s %s (ID:%d) -> %s (ID:%d)",
		username, activeAcc.Name, activeAcc.ID, next.Name, next.ID)
}

func ehuntLogoutSwitchHandler(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	sessionToken := ""
	if c, err := r.Cookie("ct_session"); err == nil {
		sessionToken = c.Value
	}
	username := "local_dev"
	var activeAcc ToolAccount
	var err error
	if cfg.BypassAuth {
		if sessionToken == "" {
			sessionToken = "local_dev_session"
		}
		activeAcc, err = loadLocalBypassAccount(cfg, sessionToken)
	} else if usesPanelAccountMode(cfg) {
		username, err = panelSessionUsername(r)
		if err == nil {
			activeAcc, err = loadPanelSessionAccount(cfg, sessionToken)
		}
	} else {
		http.Redirect(w, r, ehuntHomePath(cfg), http.StatusFound)
		return
	}
	if err != nil {
		renderNoActiveAccountsPage(w, cfg)
		return
	}
	serveEHuntLogoutSwitch(w, r, cfg, sessionToken, username, activeAcc, "ehunt_logged_out")
}
