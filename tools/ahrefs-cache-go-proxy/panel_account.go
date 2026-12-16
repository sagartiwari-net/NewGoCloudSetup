package main

import (
	"database/sql"
	"fmt"
	"log"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

var (
	ahrefsPanelMu   sync.Mutex
	ahrefsPanel     *sql.DB
	ahrefsPanelErr  error
	ahrefsPanelPath string
	// set by tests to run the panel queries against a temporary SQLite file
	panelSQLiteForTest string
	// Per-session panel account switch budget (stops Ahrefs 1↔2 reload loops).
	ahrefsPanelSwitchCounts sync.Map // sessionToken → int
)

const ahrefsPanelSwitchMax = 3

func ahrefsPanelSwitchBudgetExceeded(sessionToken string) bool {
	if sessionToken == "" {
		return false
	}
	raw, ok := ahrefsPanelSwitchCounts.Load(sessionToken)
	if !ok {
		return false
	}
	return raw.(int) >= ahrefsPanelSwitchMax
}

func ahrefsPanelSwitchBump(sessionToken string) {
	if sessionToken == "" {
		return
	}
	for {
		raw, _ := ahrefsPanelSwitchCounts.LoadOrStore(sessionToken, 0)
		n := raw.(int)
		if ahrefsPanelSwitchCounts.CompareAndSwap(sessionToken, n, n+1) {
			return
		}
	}
}

// ahrefsPanelDBPath is not the database connection. Live data is MySQL gt4rents.
// panel.db is a frozen backup; do not open it.
func ahrefsPanelDBPath() string {
	cfg := loadConfig()
	if p := strings.TrimSpace(cfg.PanelDB); p != "" {
		return p
	}
	if v := strings.TrimSpace(os.Getenv("PANEL_DB")); v != "" {
		return v
	}
	// Server default for gt4rents deploy
	if _, err := os.Stat("/www/wwwroot/gt4rents.com/panel/data"); err == nil {
		return "/www/wwwroot/gt4rents.com/panel/data/panel.db"
	}
	// Local Mac fallback
	return "/Users/sagartiwari/Desktop/oneclickgo/pending-tools/panel-api/data/panel.db"
}

func openAhrefsPanel() (*sql.DB, error) {
	path := ahrefsPanelDBPath()
	ahrefsPanelMu.Lock()
	defer ahrefsPanelMu.Unlock()
	if ahrefsPanel != nil && ahrefsPanelErr == nil && ahrefsPanelPath == path {
		return ahrefsPanel, nil
	}
	if ahrefsPanel != nil {
		_ = ahrefsPanel.Close()
		ahrefsPanel = nil
	}
	ahrefsPanelPath = path
	// Absolute paths need file:///… (3 slashes). file:/www/... is mis-parsed and fails with CANTOPEN.
	dsn := path
	if strings.HasPrefix(path, "/") {
		dsn = "file://" + path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	} else {
		dsn = "file:" + path + "?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)"
	}
	if sp := panelSQLiteForTest; sp != "" { // tests only; the server panel is MySQL
		ahrefsPanel, ahrefsPanelErr = sql.Open("sqlite", "file:"+sp+"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)")
	} else {
		ahrefsPanel, ahrefsPanelErr = sql.Open("mysql", panelMySQLDSN(loadConfig()))
	}
	if ahrefsPanelErr == nil {
		ahrefsPanel.SetMaxOpenConns(1)
		ahrefsPanelErr = ahrefsPanel.Ping()
	}
	if ahrefsPanelErr != nil {
		log.Printf("[PANEL] open failed path=%s dsn=%s err=%v", path, dsn, ahrefsPanelErr)
	} else {
		log.Printf("[PANEL] opened %s", path)
	}
	return ahrefsPanel, ahrefsPanelErr
}

func ahrefsWebsiteID(db *sql.DB, host string) int {
	if db == nil {
		return 0
	}
	var id int
	bare := panelHostOnly(host)
	_ = db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain)) IN (lower(trim(?)), lower(trim(?))) LIMIT 1`, host, bare).Scan(&id)
	if id > 0 {
		return id
	}
	if panelHostIsLocal(host) {
		_ = db.QueryRow(`SELECT id FROM websites WHERE domain=? LIMIT 1`, "127.0.0.1:5291").Scan(&id)
	}
	return id
}

func ahrefsWebsiteIDForUser(db *sql.DB, username, fallbackHost string) int {
	if db == nil {
		return 0
	}
	// Prefer the host on this request so one username on refs.upays.in does not
	// create / bill meters on another Ahrefs website (Quota Logs duplicates).
	if id := ahrefsWebsiteID(db, fallbackHost); id > 0 {
		return id
	}
	var id int
	if strings.TrimSpace(username) != "" {
		_ = db.QueryRow(`SELECT website_id FROM live_sessions WHERE username=? AND expires_at > ? ORDER BY id DESC LIMIT 1`,
			username, time.Now().UTC().Format(time.RFC3339Nano)).Scan(&id)
		if id <= 0 {
			_ = db.QueryRow(`SELECT website_id FROM live_sessions WHERE username=? AND expires_at > ? ORDER BY id DESC LIMIT 1`,
				username, time.Now().UTC().Format(time.RFC3339)).Scan(&id)
		}
		if id > 0 {
			return id
		}
	}
	return 0
}

func ahrefsParseExpiry(raw string) (time.Time, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}, false
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t, true
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func ahrefsSessionLive(db *sql.DB, token string) (websiteID, assignedID int, username string, ok bool) {
	if db == nil || strings.TrimSpace(token) == "" {
		return 0, 0, "", false
	}
	var expRaw string
	err := db.QueryRow(`SELECT COALESCE(assigned_account_id, 0), COALESCE(website_id, 0), COALESCE(username, ''), COALESCE(expires_at, '') FROM live_sessions WHERE session_token=?`, token).Scan(&assignedID, &websiteID, &username, &expRaw)
	if err != nil || websiteID <= 0 {
		return 0, 0, "", false
	}
	if exp, parsed := ahrefsParseExpiry(expRaw); parsed && time.Now().After(exp) {
		return 0, 0, "", false
	}
	return websiteID, assignedID, strings.TrimSpace(username), true
}

// ahrefsActiveUsername is the logged-in user on this website.
// Prefer the session that is on the account being switched. If that is missing,
// use the username only when this website has one logged-in user.
func ahrefsActiveUsername(db *sql.DB, websiteID, accountID int) string {
	if db == nil || websiteID <= 0 {
		return ""
	}
	rows, err := db.Query(`SELECT COALESCE(username, ''), COALESCE(assigned_account_id, 0), COALESCE(expires_at, '') FROM live_sessions WHERE website_id=? ORDER BY id DESC LIMIT 30`, websiteID)
	if err != nil {
		return ""
	}
	defer rows.Close()
	seen := map[string]struct{}{}
	var only string
	for rows.Next() {
		var name, expRaw string
		var assigned int
		if rows.Scan(&name, &assigned, &expRaw) != nil {
			continue
		}
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if exp, parsed := ahrefsParseExpiry(expRaw); parsed && time.Now().After(exp) {
			continue
		}
		if accountID > 0 && assigned == accountID {
			return name
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		only = name
	}
	if len(seen) == 1 {
		return only
	}
	return ""
}

func ahrefsPanelAccount(requestHost, sessionToken string) (AhrefsAccount, bool) {
	db, err := openAhrefsPanel()
	if err != nil {
		log.Printf("[PANEL] database open failed: %v", err)
		return AhrefsAccount{}, false
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	websiteID := ahrefsWebsiteID(db, requestHost)
	assignedID := 0
	if sessWebsite, sessAssigned, _, sessOK := ahrefsSessionLive(db, sessionToken); sessOK && (websiteID <= 0 || sessWebsite == websiteID) {
		if websiteID <= 0 {
			websiteID = sessWebsite
		}
		assignedID = sessAssigned
	}
	if websiteID <= 0 {
		return AhrefsAccount{}, false
	}
	if assignedID > 0 {
		if acc, err := ahrefsLoadAccount(db, websiteID, assignedID); err == nil {
			log.Printf("[LB] assigned account %s id=%d", acc.Name, acc.ID)
			return acc, true
		}
	}
	acc, err := ahrefsLeastUsedAccount(db, websiteID, 0)
	if err != nil {
		log.Printf("[PANEL] account lookup: %v", err)
		return AhrefsAccount{}, false
	}
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, acc.ID)
	if sessionToken != "" {
		_, _ = db.Exec(`UPDATE live_sessions SET assigned_account_id=? WHERE session_token=?`, acc.ID, sessionToken)
	}
	log.Printf("[LB] load balanced to account %s id=%d", acc.Name, acc.ID)
	return acc, true
}

func ahrefsLoadAccount(db *sql.DB, websiteID int, id int) (AhrefsAccount, error) {
	var acc AhrefsAccount
	err := db.QueryRow(`SELECT a.id, a.name, a.cookie,
		CASE WHEN TRIM(a.user_agent) != '' THEN a.user_agent ELSE COALESCE(ua.user_agent, '') END,
		CASE WHEN TRIM(COALESCE(p.endpoint, '')) != '' THEN p.endpoint ELSE a.proxy END
		FROM accounts a
		JOIN websites w ON w.id = a.website_id
		LEFT JOIN user_agents ua ON ua.id = a.user_agent_id
		LEFT JOIN proxies p ON p.id = a.proxy_id
		WHERE a.website_id=? AND a.id=? AND a.status='active' AND TRIM(a.cookie) != ''`,
		websiteID, id).Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy)
	if err != nil {
		return acc, err
	}
	if strings.TrimSpace(acc.UserAgent) == "" {
		return acc, fmt.Errorf("missing user agent")
	}
	acc.ShowLimit = true
	return acc, nil
}

func ahrefsLeastUsedAccount(db *sql.DB, websiteID int, excludeID int) (AhrefsAccount, error) {
	var acc AhrefsAccount
	q := `SELECT a.id, a.name, a.cookie,
		CASE WHEN TRIM(a.user_agent) != '' THEN a.user_agent ELSE COALESCE(ua.user_agent, '') END,
		CASE WHEN TRIM(COALESCE(p.endpoint, '')) != '' THEN p.endpoint ELSE a.proxy END
		FROM accounts a
		JOIN websites w ON w.id = a.website_id
		LEFT JOIN user_agents ua ON ua.id = a.user_agent_id
		LEFT JOIN proxies p ON p.id = a.proxy_id
		WHERE a.website_id=? AND a.status='active' AND TRIM(a.cookie) != ''`
	args := []any{websiteID}
	if excludeID > 0 {
		q += ` AND a.id != ?`
		args = append(args, excludeID)
	}
	// least load first: the account with the fewest running user sessions; ties go to the one unused longest
	q += ` ORDER BY (SELECT COUNT(*) FROM live_sessions s WHERE s.assigned_account_id = a.id AND s.website_id = a.website_id AND s.expires_at > ?) ASC,`
	args = append(args, time.Now().UTC().Format(time.RFC3339))
	q += ` CASE WHEN a.last_used_at IS NULL OR TRIM(a.last_used_at)='' THEN 0 ELSE 1 END, a.last_used_at ASC, a.id ASC LIMIT 1`
	err := db.QueryRow(q, args...).Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy)
	if err != nil {
		return acc, err
	}
	if strings.TrimSpace(acc.UserAgent) == "" {
		return acc, fmt.Errorf("missing user agent")
	}
	acc.ShowLimit = true
	return acc, nil
}

func ahrefsSessionUser(token string) string {
	if token == "" {
		return ""
	}
	db, err := openAhrefsPanel()
	if err != nil {
		return ""
	}
	var username string
	_ = db.QueryRow(`SELECT username FROM live_sessions WHERE session_token=?`, token).Scan(&username)
	return username
}

func switchAhrefsPanelAccount(requestHost, sessionToken string, current AhrefsAccount, username, reason string) (AhrefsAccount, error) {
	db, err := openAhrefsPanel()
	if err != nil {
		return AhrefsAccount{}, err
	}
	websiteID := ahrefsWebsiteID(db, requestHost)
	sessWebsite, _, sessUser, sessOK := ahrefsSessionLive(db, sessionToken)
	if websiteID <= 0 && sessOK {
		websiteID = sessWebsite
	}
	if websiteID <= 0 {
		return AhrefsAccount{}, fmt.Errorf("no website for host %s", requestHost)
	}
	if strings.TrimSpace(username) == "" && sessOK && sessWebsite == websiteID {
		username = sessUser
	}
	if strings.TrimSpace(username) == "" {
		username = ahrefsActiveUsername(db, websiteID, current.ID)
	}
	next, err := ahrefsLeastUsedAccount(db, websiteID, current.ID)
	if err != nil {
		ahrefsRecordSwitchOnce(db, websiteID, username, current.Name, "", reason)
		return AhrefsAccount{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, next.ID)
	if sessionToken != "" && sessOK && sessWebsite == websiteID {
		_, _ = db.Exec(`UPDATE live_sessions SET assigned_account_id=? WHERE session_token=?`, next.ID, sessionToken)
	}
	tmRecordSwitchLogout(db, websiteID, username, current.Name, next.Name, reason)
	log.Printf("[LB] switched %s -> %s reason=%s", current.Name, next.Name, reason)
	return next, nil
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
