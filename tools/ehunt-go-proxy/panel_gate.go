package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"html"
	"log"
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
	return panelDB, panelDBErr
}

func panelSessionUsername(r *http.Request) (string, error) {
	cookie, err := r.Cookie("ct_session")
	if err != nil || cookie.Value == "" {
		return "", fmt.Errorf("missing session")
	}
	cfg := loadConfig()
	reqHost := panelRequestHost(r, cfg.PublicHost)
	raw, ok := panelSess.Load(cookie.Value)
	if !ok {
		restored, restoreErr := restorePanelSession(cookie.Value, reqHost)
		if restoreErr != nil {
			log.Printf("[PANEL] session restore failed host=%s public=%s err=%v", reqHost, cfg.PublicHost, restoreErr)
			return "", fmt.Errorf("session not found")
		}
		panelSess.Store(cookie.Value, restored)
		log.Printf("[PANEL] session restored user=%s host=%s website_id=%d", restored.username, reqHost, restored.websiteID)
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
	sess.mu.Lock()
	websiteID := sess.websiteID
	sess.mu.Unlock()
	if !panelSessionMatchesHost(websiteID, reqHost) {
		panelSess.Delete(cookie.Value)
		log.Printf("[PANEL] session host mismatch user=%s host=%s website_id=%d", username, reqHost, websiteID)
		return "", fmt.Errorf("session is for another website")
	}
	if tracked && !fresh {
		okLive := panelLiveSessionExists(cookie.Value, reqHost)
		sess.mu.Lock()
		sess.liveChecked = time.Now()
		sess.liveOK = okLive
		sess.mu.Unlock()
		if !okLive {
			panelSess.Delete(cookie.Value)
			log.Printf("[PANEL] session ended from panel user=%s host=%s", username, reqHost)
			return "", fmt.Errorf("session ended")
		}
	}
	extendPanelSession(cookie.Value, sess)
	return username, nil
}

func panelSessionMatchesHost(websiteID int, reqHost string) bool {
	if websiteID <= 0 {
		return false
	}
	cfg := loadConfig()
	db, err := openPanelDB(cfg)
	if err != nil {
		return false
	}
	var domain string
	if err := db.QueryRow(`SELECT domain FROM websites WHERE id = ?`, websiteID).Scan(&domain); err != nil {
		return false
	}
	return panelHostOnly(domain) == panelHostOnly(reqHost)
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

// panelSessionToolHosts are domains that may own a live_session for this tool process.
// public_host is hhlm.upays.in while tenants like hhlm.amzpremium.com share the same
// binary/port — restore must accept either host's tool_id family.
func panelSessionToolHosts(publicHost, reqHost string) []string {
	seen := map[string]bool{}
	var out []string
	for _, h := range []string{publicHost, panelHostOnly(publicHost), reqHost, panelHostOnly(reqHost)} {
		h = strings.TrimSpace(strings.ToLower(h))
		if h == "" || seen[h] {
			continue
		}
		seen[h] = true
		out = append(out, h)
	}
	return out
}

func restorePanelSession(token, reqHost string) (*panelGateSession, error) {
	cfg := loadConfig()
	db, err := openPanelDB(cfg)
	if err != nil {
		return nil, err
	}
	hosts := panelSessionToolHosts(cfg.PublicHost, reqHost)
	if len(hosts) == 0 {
		return nil, fmt.Errorf("no host")
	}
	// Match session websites that share tool_id with public_host OR the request host
	// (amzpremium vs upays on the same helium10 process).
	placeholders := make([]string, len(hosts))
	args := make([]any, 0, 1+len(hosts))
	args = append(args, token)
	for i, h := range hosts {
		placeholders[i] = "lower(trim(?))"
		args = append(args, h)
	}
	inList := strings.Join(placeholders, ",")
	q := `SELECT s.username, s.expires_at, s.website_id FROM live_sessions s
		WHERE s.session_token = ?
		  AND s.website_id IN (
		    SELECT w.id FROM websites w
		    WHERE w.tool_id IN (
		      SELECT tw.tool_id FROM websites tw
		      WHERE lower(trim(tw.domain)) IN (` + inList + `)
		    )
		  )
		LIMIT 1`
	var username, expires string
	var websiteID int
	err = db.QueryRow(q, args...).Scan(&username, &expires, &websiteID)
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

func panelLiveSessionExists(sessionToken, reqHost string) bool {
	cfg := loadConfig()
	db, err := openPanelDB(cfg)
	if err != nil {
		log.Printf("[PANEL] live session check failed: %v", err)
		return false
	}
	hosts := panelSessionToolHosts(cfg.PublicHost, reqHost)
	if len(hosts) == 0 {
		return false
	}
	placeholders := make([]string, len(hosts))
	args := make([]any, 0, 1+len(hosts))
	args = append(args, sessionToken)
	for i, h := range hosts {
		placeholders[i] = "lower(trim(?))"
		args = append(args, h)
	}
	inList := strings.Join(placeholders, ",")
	q := `SELECT COUNT(*) FROM live_sessions s
		WHERE s.session_token = ?
		  AND s.website_id IN (
		    SELECT w.id FROM websites w
		    WHERE w.tool_id IN (
		      SELECT tw.tool_id FROM websites tw
		      WHERE lower(trim(tw.domain)) IN (` + inList + `)
		    )
		  )`
	var n int
	err = db.QueryRow(q, args...).Scan(&n)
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
		if websiteID > 0 && wid > 0 && wid != websiteID {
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
		renderAccessDeniedPage(w, cfg)
		return
	}
	db, err := openPanelDB(cfg)
	if err != nil {
		log.Printf("[PANEL] database open failed: %v", err)
		renderAccessDeniedPage(w, cfg)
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
		renderAccessDeniedPage(w, cfg)
		return
	}
	username := strings.TrimSpace(dbUser)
	if username == "" {
		log.Printf("[PANEL] token has empty username")
		renderAccessDeniedPage(w, cfg)
		return
	}
	var domain string
	err = db.QueryRow(`SELECT domain, COALESCE(NULLIF(session_duration, ''), 120) FROM websites WHERE id = ?`, websiteID).Scan(&domain, &durationMin)
	if err == nil {
		_, _ = db.Exec(`DELETE FROM access_tokens WHERE token=?`, token)
	}
	if err != nil {
		log.Printf("[PANEL] session_duration lookup failed user=%s wid=%d err=%v", username, websiteID, err)
		renderAccessDeniedPage(w, cfg)
		return
	}
	acc, accErr := claimPanelAccount(cfg, websiteID)
	if accErr != nil {
		log.Printf("[PANEL] no mapped account: %v", accErr)
		renderNoActiveAccountsPage(w, cfg)
		return
	}
	accID := acc.ID
	if durationMin <= 0 {
		durationMin = cfg.SessionDurationMinutes
	}
	if durationMin <= 0 {
		durationMin = 120
	}
	sessionToken, sessionExpiry, err := issuePanelSession(username, websiteID, time.Duration(durationMin)*time.Minute)
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	seen := realClientIP(r)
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
	log.Printf("[LB] claimed account '%s' (ID:%d) website_id=%d", acc.Name, acc.ID, wid)
	return acc, nil
}

const panelNewestCookieOrder = `ORDER BY CASE WHEN TRIM(COALESCE(a.cookie_updated_at, '')) = '' THEN 1 ELSE 0 END, a.cookie_updated_at DESC, a.id DESC`

func pinPanelSessionAccount(db *sql.DB, sessionToken string, acc ToolAccount, now string) {
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, acc.ID)
	_, _ = db.Exec(`UPDATE live_sessions SET assigned_account_id=? WHERE session_token=?`, acc.ID, sessionToken)
}

// loadPanelSessionAccount uses the account pinned on the live session, but follows
// a newer mapped cookie when the panel account was replaced or updated.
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
	newer, newerErr := scanPanelAccount(db.QueryRow(panelAccountSelect+`
		WHERE a.website_id = ? AND a.status = 'active' AND a.cookie != ''
		  AND ( ? <= 0 OR a.id != ? )
		  AND TRIM(COALESCE(a.cookie_updated_at, '')) != ''
		  AND COALESCE(a.cookie_updated_at, '') > COALESCE((SELECT cookie_updated_at FROM accounts WHERE id=?), '')
		`+panelNewestCookieOrder+` LIMIT 1`, websiteID, assigned, assigned, assigned))
	if newerErr == nil {
		pinPanelSessionAccount(db, sessionToken, newer, now)
		log.Printf("[LB] followed newer cookie '%s' (ID:%d) session was %d", newer.Name, newer.ID, assigned)
		return newer, nil
	}
	if assigned > 0 {
		acc, accErr := scanPanelAccount(db.QueryRow(panelAccountSelect+`
			WHERE a.id = ? AND a.website_id = ? AND a.status = 'active' AND a.cookie != ''`, assigned, websiteID))
		if accErr == nil {
			log.Printf("[LB] pinned account '%s' (ID:%d) website_id=%d cookie_len=%d", acc.Name, acc.ID, websiteID, len(strings.TrimSpace(acc.Cookie)))
			return acc, nil
		}
	}
	acc, err := scanPanelAccount(db.QueryRow(panelAccountSelect+`
		WHERE a.website_id = ? AND a.status = 'active' AND a.cookie != ''
		`+panelNewestCookieOrder+` LIMIT 1`, websiteID))
	if err != nil {
		return ToolAccount{}, err
	}
	pinPanelSessionAccount(db, sessionToken, acc, now)
	log.Printf("[LB] auto-assigned '%s' (ID:%d) website_id=%d cookie_len=%d", acc.Name, acc.ID, websiteID, len(strings.TrimSpace(acc.Cookie)))
	return acc, nil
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
		`+panelNewestCookieOrder+` LIMIT 1`, sessionToken, cfg.PublicHost, panelHostOnly(cfg.PublicHost), currentID))
	websiteID, sessUser := panelLogWebsite(db, sessionToken, cfg.PublicHost)
	if strings.TrimSpace(username) == "" {
		username = sessUser
	}
	if err != nil {
		if currentID > 0 {
			_, _ = db.Exec(`UPDATE accounts SET failure_count=failure_count+1 WHERE id=?`, currentID)
		}
		tmRecordSwitchLogout(db, websiteID, username, currentName, "(none)", "no_other_active:"+reason)
		return ToolAccount{}, fmt.Errorf("no other active account")
	}
	if currentID > 0 {
		_, _ = db.Exec(`UPDATE accounts SET failure_count=failure_count+1 WHERE id=?`, currentID)
	}
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, acc.ID)
	if sessionToken != "" {
		_, _ = db.Exec(`UPDATE live_sessions SET assigned_account_id=? WHERE session_token=?`, acc.ID, sessionToken)
	}
	if websiteID > 0 {
		tmRecordSwitchLogout(db, websiteID, username, currentName, acc.Name, reason)
	}
	log.Printf("[LB] switched '%s' (ID:%d) -> '%s' (ID:%d) reason=%s", currentName, currentID, acc.Name, acc.ID, reason)
	return acc, nil
}

func scanPanelAccount(row *sql.Row) (ToolAccount, error) {
	var acc ToolAccount
	var showLimit int
	if err := row.Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy, &showLimit); err != nil {
		return ToolAccount{}, err
	}
	acc.ShowLimit = showLimit == 1
	acc.Cookie = parseCookieFromDB(acc.Cookie)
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
	RedirectMS  int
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
		delay := card.RedirectMS
		if delay <= 0 {
			delay = 1200
		}
		redirect = `<script>setTimeout(function(){ window.location.replace(` + fmt.Sprintf("%q", card.Redirect) + `); }, ` + fmt.Sprintf("%d", delay) + `);</script>`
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
