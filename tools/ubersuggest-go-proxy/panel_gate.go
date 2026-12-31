package main

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

type panelGateSession struct {
	mu          sync.Mutex
	username    string
	websiteID   int
	expires     time.Time
	fp          string
	proof       string
	tracked     bool
	liveChecked time.Time
	liveOK      bool
}

var (
	panelDBMu  sync.Mutex
	panelDB    *sql.DB
	panelDBErr error
	panelSess  sync.Map
)

// Unused. Live data is MySQL gt4rents via panelMySQLDSN. panel.db is a frozen backup; do not open it.
func panelSQLiteDSN(path string) string {
	path = strings.TrimSpace(path)
	if path == "" {
		if _, err := os.Stat("/www/wwwroot/gt4rents.com/panel/data"); err == nil {
			path = "/www/wwwroot/gt4rents.com/panel/data/panel.db"
		} else {
			path = "/Users/sagartiwari/Desktop/oneclickgo/pending-tools/panel-api/data/panel.db"
		}
	}
	q := "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	if strings.Contains(path, "busy_timeout") {
		// already a full DSN
		return path
	}
	if strings.HasPrefix(path, "/") {
		return "file://" + path + q
	}
	return "file:" + path + q
}

func usesPanelAccountMode(cfg Config) bool {
	return strings.TrimSpace(cfg.PanelDB) != ""
}

func openPanelDB(cfg Config) (*sql.DB, error) {
	panelDBMu.Lock()
	defer panelDBMu.Unlock()
	// After reboot MySQL often comes up after the tool. A sync.Once that cached
	// the first Ping failure left every access link on Access Denied until restart.
	if panelDB != nil && panelDBErr == nil {
		if err := panelDB.Ping(); err != nil {
			log.Printf("[PANEL] ping lost err=%v — reconnecting", err)
			_ = panelDB.Close()
			panelDB = nil
			panelDBErr = err
		} else {
			return panelDB, nil
		}
	}
	panelDB, panelDBErr = sql.Open("mysql", panelMySQLDSN(cfg))
	if panelDBErr != nil {
		return panelDB, panelDBErr
	}
	panelDB.SetMaxOpenConns(1)
	panelDBErr = panelDB.Ping()
	if panelDBErr != nil {
		_ = panelDB.Close()
		panelDB = nil
	}
	if panelDBErr == nil {
		log.Printf("[PANEL] account store is MySQL gt4rents")
	}
	return panelDB, panelDBErr
}

func panelSessionUsername(r *http.Request) (string, error) {
	cookie, err := r.Cookie("ct_session")
	if err != nil || cookie.Value == "" {
		return "", fmt.Errorf("missing session")
	}
	raw, ok := panelSess.Load(cookie.Value)
	if !ok {
		restored, restoreErr := restorePanelSession(cookie.Value)
		if restoreErr != nil {
			return "", fmt.Errorf("session not found")
		}
		panelSess.Store(cookie.Value, restored)
		log.Printf("[PANEL] session restored user=%s", restored.username)
		raw = restored
	}
	sess := raw.(*panelGateSession)
	sess.mu.Lock()
	expired := time.Now().After(sess.expires)
	username := sess.username
	tracked := sess.tracked
	fresh := sess.liveOK && time.Since(sess.liveChecked) < 3*time.Second
	sess.mu.Unlock()
	if expired {
		panelSess.Delete(cookie.Value)
		return "", fmt.Errorf("session expired")
	}
	if tracked && !fresh {
		okLive := panelLiveSessionExists(cookie.Value)
		sess.mu.Lock()
		sess.liveChecked = time.Now()
		sess.liveOK = okLive
		sess.mu.Unlock()
		if !okLive {
			panelSess.Delete(cookie.Value)
			log.Printf("[PANEL] session ended from panel user=%s", username)
			return "", fmt.Errorf("session ended")
		}
	}
	extendPanelSession(cookie.Value, sess)
	return username, nil
}

func panelSessionDuration() time.Duration {
	cfg := loadConfig()
	db, err := openPanelDB(cfg)
	if err != nil {
		return 30 * time.Minute
	}
	var mins int
	_ = db.QueryRow(`SELECT session_duration FROM websites WHERE domain=?`, cfg.PublicHost).Scan(&mins)
	if mins <= 0 {
		mins = 30
	}
	return time.Duration(mins) * time.Minute
}

func extendPanelSession(token string, sess *panelGateSession) {
	window := panelSessionDuration()
	sess.mu.Lock()
	if time.Until(sess.expires) > window/3 {
		sess.mu.Unlock()
		return
	}
	sess.expires = time.Now().Add(window)
	exp := sess.expires.UTC().Format(time.RFC3339)
	sess.mu.Unlock()
	db, err := openPanelDB(loadConfig())
	if err != nil {
		return
	}
	_, _ = db.Exec(`UPDATE live_sessions SET expires_at=? WHERE session_token=?`, exp, token)
}

func restorePanelSession(token string) (*panelGateSession, error) {
	cfg := loadConfig()
	db, err := openPanelDB(cfg)
	if err != nil {
		return nil, err
	}
	var username, expires string
	var websiteID int
	err = db.QueryRow(`SELECT s.username, s.expires_at, s.website_id FROM live_sessions s
		JOIN websites w ON w.id = s.website_id
		JOIN websites owner ON owner.tool_id = w.tool_id
		WHERE s.session_token = ? AND (lower(trim(owner.domain)) = lower(trim(?)) OR lower(trim(owner.domain)) = lower(trim(?)))`, token, cfg.PublicHost, panelHostOnly(cfg.PublicHost)).Scan(&username, &expires, &websiteID)
	if err != nil {
		return nil, err
	}
	exp, err := time.Parse(time.RFC3339, expires)
	if err != nil || time.Now().After(exp) {
		return nil, fmt.Errorf("session expired")
	}
	return &panelGateSession{
		username:    username,
		websiteID:   websiteID,
		expires:     exp,
		tracked:     true,
		liveOK:      true,
		liveChecked: time.Now(),
	}, nil
}

func panelLiveSessionExists(sessionToken string) bool {
	cfg := loadConfig()
	db, err := openPanelDB(cfg)
	if err != nil {
		log.Printf("[PANEL] live session check failed: %v", err)
		return false
	}
	var n int
	err = db.QueryRow(`SELECT COUNT(*) FROM live_sessions s
		JOIN websites w ON w.id = s.website_id
		JOIN websites owner ON owner.tool_id = w.tool_id
		WHERE s.session_token = ? AND (lower(trim(owner.domain)) = lower(trim(?)) OR lower(trim(owner.domain)) = lower(trim(?)))`, sessionToken, cfg.PublicHost, panelHostOnly(cfg.PublicHost)).Scan(&n)
	if err != nil {
		log.Printf("[PANEL] live session lookup failed: %v", err)
		return false
	}
	return n > 0
}

func dropPanelSessionsFor(username string, websiteID int) {
	panelSess.Range(func(key, value any) bool {
		sess := value.(*panelGateSession)
		sess.mu.Lock()
		name := sess.username
		wid := sess.websiteID
		sess.mu.Unlock()
		if name != username {
			return true
		}
		// Only replace sessions on this same website. Opening a friend host
		// must not sign out the live tab on the owner host (or any other tenant).
		if websiteID <= 0 || wid != websiteID {
			return true
		}
		panelSess.Delete(key)
		return true
	})
}

func issuePanelSession(username string, websiteID int, duration time.Duration) (string, time.Time, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", time.Time{}, err
	}
	token := hex.EncodeToString(buf)
	expires := time.Now().Add(duration)
	dropPanelSessionsFor(username, websiteID)
	panelSess.Store(token, &panelGateSession{username: username, websiteID: websiteID, expires: expires})
	return token, expires, nil
}

func servePanelAccess(w http.ResponseWriter, r *http.Request, cfg Config) {
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		panelAccessDenied(w, cfg)
		return
	}
	db, err := openPanelDB(cfg)
	if err != nil {
		log.Printf("[PANEL] database open failed: %v", err)
		panelAccessDenied(w, cfg)
		return
	}
	reqHost := panelRequestHost(r, cfg.PublicHost)
	var dbUser, productID, clientIP, expiresRaw string
	var websiteID, durationMin int
	// Consume OTT only when website domain matches public_host or request Host.
	claim, err := db.Exec(`UPDATE access_tokens SET expires_at = '1970-01-01T00:00:00Z' WHERE token = ? AND expires_at > ?
		AND website_id IN (
			SELECT id FROM websites WHERE lower(trim(domain)) IN (lower(trim(?)), lower(trim(?)))
		)`,
		token, time.Now().UTC().Format(time.RFC3339), reqHost, panelHostOnly(reqHost))
	if err == nil {
		n, _ := claim.RowsAffected()
		if n != 1 {
			err = fmt.Errorf("token already used")
		}
	}
	if err == nil {
		err = db.QueryRow(`SELECT username, COALESCE(product_id, ''), COALESCE(client_ip, ''), expires_at, website_id FROM access_tokens WHERE token = ?`, token).Scan(&dbUser, &productID, &clientIP, &expiresRaw, &websiteID)
	}
	if err != nil {
		log.Printf("[PANEL] token rejected host=%s public_host=%s err=%v", reqHost, cfg.PublicHost, err)
		panelAccessDenied(w, cfg)
		return
	}
	username := strings.TrimSpace(dbUser)
	if username == "" {
		log.Printf("[PANEL] token has empty username")
		panelAccessDenied(w, cfg)
		return
	}
	var domain string
	err = db.QueryRow(`SELECT domain, COALESCE(NULLIF(session_duration, ''), 120) FROM websites WHERE id = ?`, websiteID).Scan(&domain, &durationMin)
	if err == nil {
		_, _ = db.Exec(`DELETE FROM access_tokens WHERE token=?`, token)
	}
	if err != nil {
		log.Printf("[PANEL] session_duration lookup failed user=%s wid=%d err=%v", username, websiteID, err)
		panelAccessDenied(w, cfg)
		return
	}
	acc, accErr := claimPanelAccount(cfg, websiteID)
	if accErr != nil {
		log.Printf("[PANEL] no mapped account: %v", accErr)
		panelNoAccounts(w, cfg)
		return
	}
	accID := acc.ID
	if durationMin <= 0 {
		durationMin = 120
	}
	sessionToken, sessionExpiry, err := issuePanelSession(username, websiteID, time.Duration(durationMin)*time.Minute)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	seen := panelClientIP(r)
	if clientIP != "" && (seen == "" || seen == "127.0.0.1" || seen == "::1") {
		seen = clientIP
	}
	recordPanelLogin(db, domain, username, sessionToken, seen, r.UserAgent(), sessionExpiry, accID)
	http.SetCookie(w, &http.Cookie{
		Name:     "ct_session",
		Value:    sessionToken,
		Path:     "/",
		Expires:  sessionExpiry,
		HttpOnly: true,
		Secure:   cookieSecure(r, cfg),
		SameSite: http.SameSiteLaxMode,
	})
	log.Printf("[PANEL] access granted user=%s product=%s", username, productID)
	renderPanelLoadingPage(w, cfg)
}

const panelAccountSelect = `SELECT a.id, a.name, a.cookie,
	CASE WHEN a.user_agent != '' THEN a.user_agent ELSE COALESCE(ua.user_agent, '') END,
	CASE WHEN TRIM(COALESCE(p.endpoint, '')) != '' THEN p.endpoint ELSE a.proxy END,
	a.show_limit
	FROM accounts a
	JOIN websites w ON w.id = a.website_id
	LEFT JOIN user_agents ua ON ua.id = a.user_agent_id
	LEFT JOIN proxies p ON p.id = a.proxy_id`

// Least recently used first. Unused accounts (empty last_used_at) go first.
const panelAccountOrder = `ORDER BY CASE WHEN a.last_used_at = '' THEN 0 ELSE 1 END, a.last_used_at ASC, a.id ASC`

var panelPickMu sync.Mutex

// claimPanelAccount picks the least recently used active account and stamps last_used_at.
// Status is left unchanged. The next login then lands on a different account.
func claimPanelAccount(cfg Config, websiteID ...int) (ToolAccount, error) {
	panelPickMu.Lock()
	defer panelPickMu.Unlock()
	db, err := openPanelDB(cfg)
	if err != nil {
		return ToolAccount{}, err
	}
	wid := 0
	if len(websiteID) > 0 {
		wid = websiteID[0]
	}
	if wid <= 0 {
		wid = panelWebsiteIDForDomain(db, cfg.PublicHost)
	}
	if wid <= 0 {
		return ToolAccount{}, fmt.Errorf("website not found for %s", cfg.PublicHost)
	}
	acc, err := scanPanelAccount(db.QueryRow(panelAccountSelect+`
		WHERE a.website_id = ? AND a.status = 'active' AND a.cookie != ''
		`+panelAccountOrder+` LIMIT 1`, wid))
	if err != nil {
		return ToolAccount{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, acc.ID)
	log.Printf("[LB] claimed account '%s' (ID:%d) for %s", acc.Name, acc.ID, cfg.PublicHost)
	return fillAccountProxy(db, acc), nil
}

// loadPanelSessionAccount uses the account pinned on the live session.
// assigned_account_id 0 means auto: claim the least recently used account and pin it.
func loadPanelSessionAccount(cfg Config, sessionToken string) (ToolAccount, error) {
	panelPickMu.Lock()
	defer panelPickMu.Unlock()
	db, err := openPanelDB(cfg)
	if err != nil {
		return ToolAccount{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var assigned, websiteID int
	err = db.QueryRow(`SELECT assigned_account_id, website_id FROM live_sessions WHERE session_token=? AND expires_at > ?`, sessionToken, now).Scan(&assigned, &websiteID)
	if err != nil {
		return ToolAccount{}, err
	}
	if !panelWebsiteSameTool(db, cfg.PublicHost, websiteID) {
		return ToolAccount{}, fmt.Errorf("session is for another website")
	}
	if assigned > 0 {
		acc, accErr := scanPanelAccount(db.QueryRow(panelAccountSelect+`
			WHERE a.id = ? AND a.website_id = ? AND a.status = 'active' AND a.cookie != ''`, assigned, websiteID))
		if accErr == nil {
			return fillAccountProxy(db, acc), nil
		}
	}
	acc, err := scanPanelAccount(db.QueryRow(panelAccountSelect+`
		WHERE a.website_id = ? AND a.status = 'active' AND a.cookie != ''
		`+panelAccountOrder+` LIMIT 1`, websiteID))
	if err != nil {
		return ToolAccount{}, err
	}
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, acc.ID)
	_, _ = db.Exec(`UPDATE live_sessions SET assigned_account_id=? WHERE session_token=?`, acc.ID, sessionToken)
	log.Printf("[LB] auto-assigned '%s' (ID:%d) to session", acc.Name, acc.ID)
	return fillAccountProxy(db, acc), nil
}

// panelSwitchAccount moves this session to the next active account.
// failure_count goes up. status stays active so the account can be used again later.
func panelSwitchAccount(cfg Config, sessionToken string, currentID int, currentName, username, reason string) (ToolAccount, error) {
	panelPickMu.Lock()
	defer panelPickMu.Unlock()
	db, err := openPanelDB(cfg)
	if err != nil {
		return ToolAccount{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	acc, err := scanPanelAccount(db.QueryRow(panelAccountSelect+`
		WHERE a.website_id = COALESCE((SELECT website_id FROM live_sessions WHERE session_token=? LIMIT 1), (SELECT id FROM websites WHERE lower(trim(domain)) IN (lower(trim(?)), lower(trim(?))) LIMIT 1)) AND a.status = 'active' AND a.cookie != '' AND a.id != ?
		`+panelAccountOrder+` LIMIT 1`, sessionToken, cfg.PublicHost, panelHostOnly(cfg.PublicHost), currentID))
	websiteID, sessUser := panelLogWebsite(db, sessionToken, cfg.PublicHost)
	if strings.TrimSpace(username) == "" {
		username = sessUser
	}
	if currentID > 0 {
		_, _ = db.Exec(`UPDATE accounts SET failure_count=failure_count+1 WHERE id=?`, currentID)
	}
	if err != nil {
		uberRecordSwitch(db, websiteID, currentID, username, currentName, "(none)", "no_other_active:"+reason, "")
		return ToolAccount{}, fmt.Errorf("no other active account")
	}
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, acc.ID)
	if sessionToken != "" {
		_, _ = db.Exec(`UPDATE live_sessions SET assigned_account_id=? WHERE session_token=?`, acc.ID, sessionToken)
	}
	var clientIP string
	if sessionToken != "" {
		_ = db.QueryRow(`SELECT client_ip FROM live_sessions WHERE session_token=?`, sessionToken).Scan(&clientIP)
	}
	uberRecordSwitch(db, websiteID, currentID, username, currentName, acc.Name, reason, clientIP)
	log.Printf("[LB] switched '%s' (ID:%d) -> '%s' (ID:%d) reason=%s", currentName, currentID, acc.Name, acc.ID, reason)
	return fillAccountProxy(db, acc), nil
}

// fillAccountProxy uses the panel proxy when this account has none.
// Ubersuggest's API rejects the server IP. The same cookie succeeds through that proxy.
func fillAccountProxy(db *sql.DB, acc ToolAccount) ToolAccount {
	if db == nil || strings.TrimSpace(acc.Proxy) != "" {
		return acc
	}
	var endpoint string
	err := db.QueryRow(`SELECT endpoint FROM proxies WHERE status = 'active' AND TRIM(COALESCE(endpoint, '')) != '' ORDER BY id LIMIT 1`).Scan(&endpoint)
	if err != nil {
		return acc
	}
	acc.Proxy = strings.TrimSpace(endpoint)
	if acc.Proxy != "" {
		if _, loaded := proxyFallbackLogged.LoadOrStore(acc.ID, true); !loaded {
			log.Printf("[UBER] account %d has no proxy, using the active panel proxy", acc.ID)
		}
	}
	return acc
}

var proxyFallbackLogged sync.Map

func scanPanelAccount(row *sql.Row) (ToolAccount, error) {
	var acc ToolAccount
	var showLimit int
	if err := row.Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy, &showLimit); err != nil {
		return ToolAccount{}, err
	}
	acc.ShowLimit = showLimit == 1
	acc.Cookie = panelCookieForAccount(acc.Cookie)
	if strings.TrimSpace(acc.Cookie) == "" {
		return ToolAccount{}, fmt.Errorf("mapped account cookie is empty")
	}
	return acc, nil
}

func recordPanelLogin(db *sql.DB, domain, username, sessionToken, clientIP, userAgent string, expires time.Time, accountID int) {
	var websiteID int
	if err := db.QueryRow(`SELECT id FROM websites WHERE domain=?`, domain).Scan(&websiteID); err != nil {
		log.Printf("[PANEL] login not recorded: %v", err)
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`DELETE FROM live_sessions WHERE username=? AND website_id=?`, username, websiteID)
	_, err := db.Exec(`INSERT INTO live_sessions (website_id, session_token, username, client_ip, fingerprint, expires_at, created_at, assigned_account_id) VALUES (?,?,?,?,?,?,?,?)`,
		websiteID, sessionToken, username, clientIP, "", expires.UTC().Format(time.RFC3339), now, accountID)
	if err != nil {
		log.Printf("[PANEL] live session insert failed: %v", err)
		return
	}
	if raw, ok := panelSess.Load(sessionToken); ok {
		sess := raw.(*panelGateSession)
		sess.mu.Lock()
		sess.tracked = true
		sess.mu.Unlock()
	}
	if _, err = db.Exec(`INSERT INTO login_events (website_id, username, client_ip, user_agent, logged_in_at) VALUES (?,?,?,?,?)`,
		websiteID, username, clientIP, userAgent, now); err != nil {
		log.Printf("[PANEL] login event insert failed: %v", err)
	}
	noteAccessPattern(db, websiteID, username, clientIP, userAgent)
}

func toolDisplayName(cfg Config) string {
	name := strings.TrimSpace(cfg.ToolName)
	if name == "" {
		return "Tool"
	}
	return name
}

func renderProxyProblem(w http.ResponseWriter, r *http.Request) {
	if isDocumentNavigation(r) || strings.Contains(r.Header.Get("Accept"), "text/html") {
		writeLightCard(w, http.StatusBadGateway, lightCard{
			Title:   "Proxy problem",
			Heading: "Proxy problem",
			Message: "This tool cannot reach the site through its proxy. Please contact the admin or support team.",
			Footer:  "Nothing is wrong with your own account",
		})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadGateway)
	fmt.Fprintf(w, `{"error":"proxy_unavailable","message":"This tool cannot reach the site through its proxy. Please contact the admin or support team."}`)
}

func renderPanelLoadingPage(w http.ResponseWriter, cfg Config) {
	home := cfg.HomePath
	if home == "" {
		home = "/"
	}
	writeLightCard(w, http.StatusOK, lightCard{
		Title:       "Authenticating",
		Heading:     "Authenticating...",
		Message:     "You are using Tools. Please wait a moment while we verify your secure access request.",
		Badge:       "Verifying your request...",
		Footer:      "Secure session initialization in progress",
		Spin:        true,
		ExtraScript: deviceBootScript(home),
	})
}

type lightCard struct {
	Title       string
	Heading     string
	Message     string
	Badge       string
	Footer      string
	Spin        bool
	Redirect    string
	ExtraScript string
}

func writeLightCard(w http.ResponseWriter, status int, card lightCard) {
	spinClass := "ring"
	if card.Spin {
		spinClass = "ring spin"
	}
	badge := ""
	if card.Badge != "" {
		badge = `<div class="pill"><span class="dot"></span>` + html.EscapeString(card.Badge) + `</div>`
	}
	footer := ""
	if card.Footer != "" {
		footer = `<p class="foot">` + html.EscapeString(card.Footer) + `</p>`
	}
	redirect := ""
	if card.Redirect != "" {
		redirect = `<script>setTimeout(function(){ window.location.replace(` + fmt.Sprintf("%q", card.Redirect) + `); }, 1200);</script>`
	}
	redirect += card.ExtraScript
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1.0">
<title>%s</title>
<style>
* { box-sizing:border-box;margin:0;padding:0; }
body { min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px;background:#eef3f8;color:#0f172a;font-family:system-ui,-apple-system,Segoe UI,sans-serif; }
.card { width:min(440px,100%%);background:#fff;border-radius:28px;box-shadow:0 24px 60px rgba(15,23,42,.08);padding:48px 36px 36px;text-align:center; }
.ring { width:78px;height:78px;margin:0 auto 22px;border-radius:50%%;background:conic-gradient(#3b82f6 0 70deg,#e7eef8 70deg 360deg);display:grid;place-items:center; }
.ring.spin { animation:spin .9s linear infinite; }
.lock { width:64px;height:64px;border-radius:50%%;background:#fff;display:grid;place-items:center;font-size:26px; }
.ring.spin .lock { animation:spin .9s linear infinite reverse; }
h1 { font-size:28px;line-height:1.2;font-weight:800;letter-spacing:-.03em;margin-bottom:12px; }
.msg { color:#64748b;font-size:15px;line-height:1.55; }
.brand { color:#2563eb;font-weight:700; }
.pill { margin:22px auto 0;display:inline-flex;align-items:center;gap:8px;padding:8px 14px;border:1px solid #e6ebf2;border-radius:999px;color:#334155;font-size:14px;background:#fff; }
.dot { width:14px;height:14px;border-radius:50%%;border:2px solid #dbe4f0;border-top-color:#3b82f6;animation:spin .8s linear infinite; }
.foot { margin-top:18px;color:#94a3b8;font-size:13px; }
@keyframes spin { to { transform:rotate(360deg); } }
</style>
</head>
<body>
<div class="card">
<div class="%s"><div class="lock">🔒</div></div>
<h1>%s</h1>
<p class="msg">%s</p>
%s
%s
</div>
%s
</body>
</html>`, html.EscapeString(card.Title), spinClass, html.EscapeString(card.Heading), card.Message, badge, footer, redirect)
}

func cookieSecure(r *http.Request, cfg Config) bool {
	// Pre-SSL: overlays use public_scheme=http. Never mark cookies Secure or CF X-Forwarded-Proto=https drops them on http:// pages.
	if strings.EqualFold(strings.TrimSpace(cfg.PublicScheme), "http") {
		return false
	}
	if r.TLS != nil {
		return true
	}
	if strings.Contains(strings.ToLower(r.Header.Get("X-Forwarded-Proto")), "https") {
		return true
	}
	if r.Header.Get("X-Forwarded-Ssl") == "on" {
		return true
	}
	return strings.EqualFold(cfg.PublicScheme, "https")
}

type ToolAccount struct {
	ID        int
	Name      string
	Cookie    string
	UserAgent string
	Proxy     string
	ShowLimit bool
}

func panelClientIP(r *http.Request) string {
	if ip := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); ip != "" {
		return strings.TrimSpace(strings.Split(ip, ",")[0])
	}
	if ip := strings.TrimSpace(r.Header.Get("X-Real-IP")); ip != "" {
		return ip
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func panelAccessDenied(w http.ResponseWriter, cfg Config) {
	writeLightCard(w, http.StatusForbidden, lightCard{
		Title:   "Access Denied",
		Heading: "Access Denied",
		Message: "You cannot open Tools directly. Open it from your access link.",
		Footer:  "A direct visit is not allowed",
	})
}

func panelNoAccounts(w http.ResponseWriter, cfg Config) {
	writeLightCard(w, http.StatusServiceUnavailable, lightCard{
		Title:   "Temporarily Unavailable",
		Heading: "Temporarily Unavailable",
		Message: "This tool is temporarily unavailable. Please try again in a few minutes.",
	})
}

func panelCookieForAccount(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	// Keep the GoAuto JSON. The session header is built later so domain is still known.
	return trimmed
}

func panelFlattenCookies(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "[") || strings.HasPrefix(trimmed, "{") {
		entries := panelCookieEntries(trimmed)
		if len(entries) > 0 {
			parts := make([]string, 0, len(entries))
			seen := map[string]bool{}
			for _, e := range entries {
				if e.name == "" || seen[e.name] {
					continue
				}
				seen[e.name] = true
				parts = append(parts, e.name+"="+e.value)
			}
			if len(parts) > 0 {
				return strings.Join(parts, "; ")
			}
		}
	}
	return trimmed
}

type panelCookieEntry struct {
	name   string
	value  string
	domain string
}

type panelJSONCookie struct {
	Name   string          `json:"name"`
	Value  json.RawMessage `json:"value"`
	Domain string          `json:"domain"`
}

func (c panelJSONCookie) stringValue() string {
	raw := bytes.TrimSpace(c.Value)
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

func panelCookieEntries(raw string) []panelCookieEntry {
	var rows []panelJSONCookie
	if strings.HasPrefix(strings.TrimSpace(raw), "[") {
		if err := json.Unmarshal([]byte(raw), &rows); err != nil {
			return nil
		}
	} else {
		var wrap struct {
			Cookies []panelJSONCookie `json:"cookies"`
			Storage struct {
				Cookies []panelJSONCookie `json:"cookies"`
			} `json:"storage"`
		}
		if err := json.Unmarshal([]byte(raw), &wrap); err != nil {
			return nil
		}
		rows = wrap.Cookies
		if len(rows) == 0 {
			rows = wrap.Storage.Cookies
		}
	}
	out := make([]panelCookieEntry, 0, len(rows))
	for _, row := range rows {
		out = append(out, panelCookieEntry{name: row.Name, value: row.stringValue(), domain: row.Domain})
	}
	return out
}

// preparePanelRequest enforces the panel gate. handled means the response is already written.
func preparePanelRequest(w http.ResponseWriter, r *http.Request, cfg Config) (ToolAccount, *http.Request, bool) {
	if !usesPanelAccountMode(cfg) {
		return ToolAccount{}, r, false
	}
	switch r.URL.Path {
	case "/access":
		servePanelAccess(w, r, cfg)
		return ToolAccount{}, r, true
	case "/api/device-bind":
		deviceBindHandler(w, r)
		return ToolAccount{}, r, true
	case "/tm-device-sw.js":
		serveDeviceSW(w, r)
		return ToolAccount{}, r, true
	}
	if _, err := panelSessionUsername(r); err != nil {
		if strings.Contains(strings.ToLower(r.URL.Path), "favicon") {
			return ToolAccount{}, r, false
		}
		panelAccessDenied(w, cfg)
		return ToolAccount{}, r, true
	}
	if rejectPanelDevice(w, r, cfg) {
		return ToolAccount{}, r, true
	}
	token := ""
	if c, err := r.Cookie("ct_session"); err == nil {
		token = c.Value
	}
	acc, err := loadPanelSessionAccount(cfg, token)
	if err != nil {
		log.Printf("[PANEL] mapped account unavailable: %v", err)
		panelNoAccounts(w, cfg)
		return ToolAccount{}, r, true
	}
	return acc, attachPanelUpstream(r, acc.Proxy), false
}

func panelMySQLDSN(cfg Config) string {
	// Panel data is always MySQL gt4rents. Ignore legacy mysql_user=root / mysql_db from old tool configs.
	host := strings.TrimSpace(os.Getenv("GT4RENTS_MYSQL_HOST"))
	if host == "" {
		host = "127.0.0.1"
	}
	port := strings.TrimSpace(os.Getenv("GT4RENTS_MYSQL_PORT"))
	if port == "" {
		port = "3306"
	}
	user := strings.TrimSpace(os.Getenv("GT4RENTS_MYSQL_USER"))
	if user == "" {
		user = "gt4rents"
	}
	name := strings.TrimSpace(os.Getenv("GT4RENTS_MYSQL_DB"))
	if name == "" {
		name = "gt4rents"
	}
	pass := os.Getenv("GT4RENTS_MYSQL_PASSWORD")
	if pass == "" {
		pass = cfg.MySQLPassword
	}
	return url.UserPassword(user, pass).String() + "@tcp(" + host + ":" + port + ")/" + name + "?charset=utf8mb4&parseTime=false&sql_mode=ANSI_QUOTES"
}
