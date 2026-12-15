package main

import (
	"database/sql"
	"log"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

var (
	semrushPanelMu     sync.Mutex
	semrushPanel       *sql.DB
	semrushPanelErr    error
	semrushPanelLogged int
	semrushPanelLogMu  sync.Mutex
	semrushPanelPath   string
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
	q := "?_pragma=busy_timeout(20000)&_pragma=journal_mode(WAL)&_pragma=foreign_keys(1)"
	if strings.HasPrefix(path, "/") {
		return "file://" + path + q
	}
	return "file:" + path + q
}

// semrushPanelDBPath is not the database connection. Live data is MySQL gt4rents.
// panel.db is a frozen backup; do not open it.
func semrushPanelDBPath() string {
	cfg := loadConfig()
	if p := strings.TrimSpace(cfg.PanelDB); p != "" {
		return p
	}
	if v := strings.TrimSpace(os.Getenv("PANEL_DB")); v != "" {
		return v
	}
	if _, err := os.Stat("/www/wwwroot/gt4rents.com/panel/data"); err == nil {
		return "/www/wwwroot/gt4rents.com/panel/data/panel.db"
	}
	return "/Users/sagartiwari/Desktop/oneclickgo/pending-tools/panel-api/data/panel.db"
}

func openSemrushPanel() (*sql.DB, error) {
	semrushPanelMu.Lock()
	defer semrushPanelMu.Unlock()
	// After a server reboot MySQL often comes up after gt4-smrs. A sync.Once that
	// cached the first Ping failure left every reseller on Access Denied until a
	// manual restart. Retry when the previous open failed.
	if semrushPanel != nil && semrushPanelErr == nil {
		if err := semrushPanel.Ping(); err != nil {
			log.Printf("[PANEL] ping lost err=%v — reconnecting", err)
			_ = semrushPanel.Close()
			semrushPanel = nil
			semrushPanelErr = err
		} else {
			return semrushPanel, nil
		}
	}
	semrushPanelPath = semrushPanelDBPath()
	semrushPanel, semrushPanelErr = sql.Open("mysql", panelMySQLDSN(loadConfig()))
	if semrushPanelErr == nil {
		semrushPanel.SetMaxOpenConns(8)
		semrushPanel.SetConnMaxLifetime(5 * time.Minute)
		semrushPanelErr = semrushPanel.Ping()
	}
	if semrushPanelErr != nil {
		if semrushPanel != nil {
			_ = semrushPanel.Close()
			semrushPanel = nil
		}
		log.Printf("[PANEL] open failed path=%s err=%v", semrushPanelPath, semrushPanelErr)
	} else {
		log.Printf("[PANEL] opened mysql gt4rents (panel_db marker=%s)", semrushPanelPath)
	}
	return semrushPanel, semrushPanelErr
}

func panelSemrushCookie(publicHost string) string {
	db, err := openSemrushPanel()
	if err != nil {
		log.Printf("[PANEL] database open failed: %v", err)
		return ""
	}
	websiteID := semrushWebsiteID(db, publicHost)
	if websiteID <= 0 {
		log.Printf("[PANEL] no website for host %s", publicHost)
		return ""
	}
	semrushAccountMu.Lock()
	acc, err := semrushClaimLeastBusy(db, websiteID, nil)
	semrushAccountMu.Unlock()
	if err != nil {
		log.Printf("[PANEL] no Semrush account cookie: %v", err)
		return ""
	}
	id, name, header := acc.ID, acc.Name, acc.Cookie
	if strings.TrimSpace(header) == "" {
		log.Printf("[PANEL] account %s id=%d cookie did not parse", name, id)
		return ""
	}
	semrushPanelLogMu.Lock()
	if semrushPanelLogged != id {
		log.Printf("[PANEL] cookie from account %s id=%d (%d cookies)", name, id, strings.Count(header, ";")+1)
		semrushPanelLogged = id
	}
	semrushPanelLogMu.Unlock()
	return header
}

func semrushWebsiteID(db *sql.DB, host string) int {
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
		_ = db.QueryRow(`SELECT id FROM websites WHERE domain=? LIMIT 1`, "127.0.0.1:5141").Scan(&id)
	}
	return id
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
