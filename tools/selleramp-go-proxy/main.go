package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/andybalholm/brotli"
	_ "github.com/go-sql-driver/mysql"
	utls "github.com/refraction-networking/utls"
	"golang.org/x/net/http2"
	"golang.org/x/net/proxy"
)

// ── CONFIG ────────────────────────────────────────────────────────────────────

// Config holds all runtime-configurable settings loaded from config.json.
// Hot-reloadable: file is re-read on every request if it has changed.
type Config struct {
	Port                   string `json:"port"`
	TargetURL              string `json:"target_url"`
	CDNURL                 string `json:"cdn_url"`
	PublicHost             string `json:"public_host"`
	PublicScheme           string `json:"public_scheme"`
	MySQLHost              string `json:"mysql_host"`
	MySQLPort              string `json:"mysql_port"`
	MySQLUser              string `json:"mysql_user"`
	MySQLPassword          string `json:"mysql_password"`
	MySQLDB                string `json:"mysql_db"`
	SecretKey              string `json:"secret_key"`
	SessionDurationMinutes int    `json:"session_duration_minutes"`
	MemberAreaURL          string `json:"member_area_url"`
	// ── Generic tool settings ──
	ToolName    string `json:"tool_name"`
	CreditLabel string `json:"credit_label"`
	ExportLabel string `json:"export_label"`
	HomePath    string `json:"home_path"`
	// CountedPaths: exact API paths that consume 1 credit each
	CountedPaths []string `json:"counted_paths"`
	// CountedPrefixes: path prefixes that consume 1 credit (e.g. "/dashboard/")
	CountedPrefixes []string `json:"counted_prefixes"`
	// BlockedPaths: exact paths to block (account/billing/settings pages)
	BlockedPaths []string `json:"blocked_paths"`
	// BlockedPrefixes: path prefixes to block
	BlockedPrefixes []string `json:"blocked_prefixes"`
	// ExtraCDNDomains: additional domains to rewrite in HTML responses
	ExtraCDNDomains []string `json:"extra_cdn_domains"`
	// SensitiveCookies: cookie names to strip from user's browser (prevent hijack)
	SensitiveCookies []string `json:"sensitive_cookies"`
	// WatchdogTriggers: client-side text patterns that trigger account rotation
	WatchdogTriggers []string `json:"watchdog_triggers"`
	// DisableExportTracking: set true for tools that don't have CSV export (ChatGPT, etc.)
	DisableExportTracking bool `json:"disable_export_tracking"`
	// CookieDomainSuffix: only forward upstream cookies to hosts ending with this (e.g. "selleramp.com")
	CookieDomainSuffix string `json:"cookie_domain_suffix"`
	// InjectCSS: raw CSS injected into every HTML response (e.g. hide nav bar)
	InjectCSS string `json:"inject_css"`
	// UserAgent override
	UserAgent string `json:"user_agent"`
	// CookieFile: path to cookie.txt file (legacy, optional)
	CookieFile string `json:"cookie_file"`
	// PanelDB is the local panel database. When set, Open comes from the panel access link.
	PanelDB   string `json:"panel_db"`
	WebsiteID int    `json:"website_id"`
	// BypassAuth: bypasses database user authentication and loads cookie.txt directly (useful for testing without security)
	BypassAuth bool `json:"bypass_auth"`
}

const defaultConfigFile = "config.json"

func configFile() string {
	if path := strings.TrimSpace(os.Getenv("SELLERAMP_CONFIG")); path != "" {
		return path
	}
	if path := strings.TrimSpace(os.Getenv("H10_CONFIG")); path != "" {
		return path
	}
	return defaultConfigFile
}

var (
	creditHitCache   sync.Map
	currentConfig    Config
	configModTime    time.Time
	currentWebsiteID int  = 1
	dbConnected      bool = false
	cachedAPIUID     string
	cachedAPIToken   string
	apiCredMu        sync.RWMutex
	defaultConfig    = Config{
		UserAgent:              "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36",
		Port:                   "7860",
		CookieFile:             "cookie.txt",
		TargetURL:              "https://chatgpt.com",
		CDNURL:                 "https://cdn.oaistatic.com",
		PublicHost:             "gpt.yourdomain.com",
		PublicScheme:           "https",
		MySQLHost:              "127.0.0.1",
		MySQLPort:              "3306",
		MySQLUser:              "root",
		MySQLPassword:          "",
		MySQLDB:                "toolsmandi_db",
		SecretKey:              "your_secret_key_here",
		SessionDurationMinutes: 120,
		MemberAreaURL:          "https://members.yourdomain.com/",
		ToolName:               "Tool",
		CreditLabel:            "Credits",
		ExportLabel:            "Exports",
		HomePath:               "/",
		CountedPaths:           []string{},
		CountedPrefixes:        []string{},
		BlockedPaths:           []string{},
		BlockedPrefixes:        []string{},
		ExtraCDNDomains:        []string{},
		SensitiveCookies:       []string{},
		WatchdogTriggers:       []string{},
		DisableExportTracking:  false,
	}
)

func resolveWebsiteID(publicHost string) {
	cfg := loadConfig()
	if cfg.WebsiteID > 0 {
		currentWebsiteID = cfg.WebsiteID
		log.Printf("[DB] Using config website_id = %d (public_host=%s)", currentWebsiteID, publicHost)
	}

	if !dbConnected {
		if currentWebsiteID <= 0 {
			currentWebsiteID = 1
		}
		log.Printf("[LOCAL] Running in Standalone/Local mode, website_id = %d", currentWebsiteID)
		return
	}
	if publicHost == "" {
		if currentWebsiteID <= 0 {
			currentWebsiteID = 1
			log.Printf("[DB] public_host empty — website_id = 1")
		}
		return
	}
	var wid int
	err := db.QueryRow("SELECT id FROM ahrefs_websites WHERE domain = ? OR domain = ?", publicHost, strings.TrimPrefix(publicHost, "www.")).Scan(&wid)
	if err == sql.ErrNoRows {
		if currentWebsiteID > 0 {
			log.Printf("[DB] ⚠️ Domain '%s' not found — keeping config website_id = %d", publicHost, currentWebsiteID)
			return
		}
		log.Printf("[DB] ⚠️ Domain '%s' not registered in ahrefs_websites! Using website_id = 1", publicHost)
		currentWebsiteID = 1
	} else if err != nil {
		if currentWebsiteID > 0 {
			log.Printf("[DB] ⚠️ Domain lookup error (%v) — keeping config website_id = %d", err, currentWebsiteID)
			return
		}
		log.Printf("[DB] ⚠️ Error querying website_id for '%s': %v. Using website_id = 1", publicHost, err)
		currentWebsiteID = 1
	} else {
		if currentWebsiteID > 0 && currentWebsiteID != wid {
			log.Printf("[DB] Domain '%s' maps to id=%d but config website_id=%d — using config value", publicHost, wid, currentWebsiteID)
		} else {
			currentWebsiteID = wid
			log.Printf("[DB] Resolved website_id = %d for domain '%s' ✅", currentWebsiteID, publicHost)
		}
	}
}

func loadConfig() Config {
	path := configFile()
	info, err := os.Stat(path)
	if err != nil {
		return currentConfig
	}
	if !info.ModTime().After(configModTime) {
		return currentConfig
	}
	data, err := os.ReadFile(path)
	if err != nil {
		log.Printf("[CONFIG] Read error: %v — using previous config", err)
		return currentConfig
	}
	var cfg Config
	if err := json.Unmarshal(data, &cfg); err != nil {
		log.Printf("[CONFIG] Parse error: %v — using previous config", err)
		return currentConfig
	}
	// Fill defaults
	if cfg.UserAgent == "" {
		cfg.UserAgent = defaultConfig.UserAgent
	}
	if cfg.Port == "" {
		cfg.Port = defaultConfig.Port
	}
	if cfg.CookieFile == "" {
		cfg.CookieFile = defaultConfig.CookieFile
	}
	if cfg.TargetURL == "" {
		cfg.TargetURL = defaultConfig.TargetURL
	}
	if cfg.CDNURL == "" {
		cfg.CDNURL = defaultConfig.CDNURL
	}
	if cfg.PublicScheme == "" {
		cfg.PublicScheme = "https"
	}
	if cfg.MySQLHost == "" {
		cfg.MySQLHost = defaultConfig.MySQLHost
	}
	if cfg.MySQLPort == "" {
		cfg.MySQLPort = defaultConfig.MySQLPort
	}
	if cfg.MySQLUser == "" {
		cfg.MySQLUser = defaultConfig.MySQLUser
	}
	if cfg.MySQLDB == "" {
		cfg.MySQLDB = defaultConfig.MySQLDB
	}
	if cfg.SecretKey == "" {
		cfg.SecretKey = defaultConfig.SecretKey
	}
	if cfg.SessionDurationMinutes <= 0 {
		cfg.SessionDurationMinutes = defaultConfig.SessionDurationMinutes
	}
	if cfg.ToolName == "" {
		cfg.ToolName = defaultConfig.ToolName
	}
	if cfg.CreditLabel == "" {
		cfg.CreditLabel = defaultConfig.CreditLabel
	}
	if cfg.HomePath == "" {
		cfg.HomePath = defaultConfig.HomePath
	}

	currentConfig = cfg
	configModTime = info.ModTime()
	log.Printf("[CONFIG] Reloaded from %s ✅ (tool: %s, target: %s)", path, cfg.ToolName, cfg.TargetURL)
	return currentConfig
}

// ── DATABASE SYSTEM ───────────────────────────────────────────────────────────

var db *sql.DB

func initDB(cfg Config) {
	dsn := fmt.Sprintf("%s:%s@tcp(%s:%s)/%s?parseTime=true&loc=Asia%%2FKolkata",
		cfg.MySQLUser, cfg.MySQLPassword, cfg.MySQLHost, cfg.MySQLPort, cfg.MySQLDB)
	var err error
	db, err = sql.Open("mysql", dsn)
	if err != nil {
		log.Fatalf("[DB] Failed to open database pool: %v", err)
	}
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(5 * time.Minute)
	if err := db.Ping(); err != nil {
		log.Printf("[DB] ⚠️ Database not reachable: %v. Running in STANDALONE/LOCAL mode using '%s' fallback.", err, cfg.CookieFile)
		dbConnected = false
		return
	}
	dbConnected = true
	log.Printf("[DB] Connected to MySQL successfully! Database: %s ✅", cfg.MySQLDB)

	if strings.TrimSpace(cfg.PanelDB) != "" {
		log.Printf("[DB] panel mode: skip legacy ahrefs_* table create")
		return
	}
	tables := []string{
		`CREATE TABLE IF NOT EXISTS ahrefs_accounts (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			name VARCHAR(100) NOT NULL,
			cookie TEXT NOT NULL,
			user_agent TEXT NOT NULL,
			proxy VARCHAR(255) DEFAULT '',
			show_limit TINYINT(1) DEFAULT 1,
			status ENUM('active','logged_out','blocked') DEFAULT 'active',
			last_used_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			failure_count INT DEFAULT 0,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id), INDEX (status)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_users (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			username VARCHAR(100) NOT NULL,
			credit_limit INT DEFAULT 50,
			export_limit INT DEFAULT 100000,
			custom_limit_expire_at DATETIME DEFAULT NULL,
			status ENUM('active','suspended') DEFAULT 'active',
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id), INDEX (username)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_credit_logs (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			username VARCHAR(100) NOT NULL,
			endpoint VARCHAR(255) NOT NULL,
			timestamp DATETIME DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id), INDEX (username), INDEX (timestamp)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_export_logs (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			username VARCHAR(100) NOT NULL,
			rows_count INT NOT NULL,
			endpoint VARCHAR(255) NOT NULL,
			timestamp DATETIME DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id), INDEX (username), INDEX (timestamp)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_products (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			product_id VARCHAR(100) NOT NULL,
			product_name VARCHAR(200) DEFAULT '',
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_tokens (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			token VARCHAR(128) NOT NULL UNIQUE,
			username VARCHAR(100) NOT NULL,
			client_ip VARCHAR(64) NOT NULL,
			expires_at DATETIME NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			INDEX (token), INDEX (expires_at)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_sessions (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			session_token VARCHAR(128) NOT NULL UNIQUE,
			username VARCHAR(100) NOT NULL,
			client_ip VARCHAR(64) NOT NULL,
			assigned_account_id INT DEFAULT NULL,
			expires_at DATETIME NOT NULL,
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id), INDEX (session_token), INDEX (expires_at)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_violations_logs (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			username VARCHAR(100) NOT NULL,
			client_ip VARCHAR(50) NOT NULL,
			attempted_path VARCHAR(255) NOT NULL,
			timestamp DATETIME DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id), INDEX (username), INDEX (timestamp)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_switch_logs (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			session_token VARCHAR(128),
			username VARCHAR(100),
			from_account_id INT,
			from_account_name VARCHAR(100),
			to_account_id INT,
			to_account_name VARCHAR(100),
			reason VARCHAR(255),
			switched_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id), INDEX (switched_at)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_login_logs (
			id INT AUTO_INCREMENT PRIMARY KEY,
			website_id INT NOT NULL DEFAULT 1,
			username VARCHAR(100) NOT NULL,
			client_ip VARCHAR(64) NOT NULL,
			user_agent TEXT,
			logged_in_at DATETIME DEFAULT CURRENT_TIMESTAMP,
			INDEX (website_id), INDEX (username), INDEX (logged_in_at)
		) ENGINE=InnoDB;`,
		`CREATE TABLE IF NOT EXISTS ahrefs_websites (
			id INT AUTO_INCREMENT PRIMARY KEY,
			tool_id INT NOT NULL DEFAULT 1,
			name VARCHAR(100) NOT NULL,
			domain VARCHAR(255) NOT NULL UNIQUE,
			secret_key VARCHAR(255) NOT NULL,
			session_duration INT DEFAULT 120,
			default_credit_limit INT DEFAULT 50,
			default_export_limit INT DEFAULT 100000,
			limit_label_1 VARCHAR(50) DEFAULT 'Credits',
			limit_label_2 VARCHAR(50) DEFAULT '',
			created_at TIMESTAMP DEFAULT CURRENT_TIMESTAMP
		) ENGINE=InnoDB;`,
	}
	for i, q := range tables {
		if _, err := db.Exec(q); err != nil {
			log.Printf("[DB] ⚠️ Table %d create error: %v", i+1, err)
		}
	}
	_, _ = db.Exec("ALTER TABLE ahrefs_websites ADD COLUMN proxy VARCHAR(255) DEFAULT ''")
	_, _ = db.Exec("DELETE FROM ahrefs_tokens WHERE expires_at < NOW()")
	_, _ = db.Exec("DELETE FROM ahrefs_sessions WHERE expires_at < NOW()")
	log.Printf("[DB] Startup cleanup done ✅")
}

// ── CREDIT / LIMIT SYSTEM ─────────────────────────────────────────────────────

func isCountedPath(path string, cfg Config) bool {
	if idx := strings.Index(path, "?"); idx != -1 {
		path = path[:idx]
	}
	path = strings.TrimSuffix(path, "/")
	for _, p := range cfg.CountedPaths {
		if path == p {
			return true
		}
	}
	for _, prefix := range cfg.CountedPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func isBlockedPath(path string, cfg Config) bool {
	if idx := strings.Index(path, "?"); idx != -1 {
		path = path[:idx]
	}
	path = strings.TrimSuffix(path, "/")
	// NextAuth session poll must stay open. Blocking "/r/api/auth/session" (prefix)
	// broke Amazon extension product panels ("Error undefined") and cascaded into
	// Access Denied / cookie_share kills on refresh.
	if path == "/r/api/auth/session" {
		return false
	}
	for _, p := range cfg.BlockedPaths {
		if path == p {
			return true
		}
	}
	for _, prefix := range cfg.BlockedPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// writeSellerAmpNextAuthSession answers Next.js /r/api/auth/session without
// hitting upstream NextAuth (premium cookies are Yii-era; NextAuth would 401).
func writeSellerAmpNextAuthSession(w http.ResponseWriter, username string) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if strings.TrimSpace(username) == "" || username == "guest_static" {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("null"))
		return
	}
	exp := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	name, _ := json.Marshal(username)
	fmt.Fprintf(w, `{"user":{"name":%s,"email":%s},"expires":%q}`, name, name, exp)
}

func startDailyResetCron() {
	go func() {
		for {
			loc, err := time.LoadLocation("Asia/Kolkata")
			if err != nil {
				loc = time.Local
			}
			now := time.Now().In(loc)
			next := time.Date(now.Year(), now.Month(), now.Day()+1, 0, 0, 0, 0, loc)
			time.Sleep(next.Sub(now))
			if dbConnected && db != nil {
				if _, err := db.Exec("DELETE FROM ahrefs_credit_logs WHERE website_id = ? AND DATE(timestamp) < CURDATE()", currentWebsiteID); err != nil {
					log.Printf("[CRON] Credit log cleanup failed: %v", err)
				} else {
					log.Printf("[CRON] Midnight IST: daily credit logs reset for website_id=%d ✅", currentWebsiteID)
				}
			}
		}
	}()
}

// ── ACCOUNT SYSTEM ────────────────────────────────────────────────────────────

type ToolAccount struct {
	ID        int
	Name      string
	Cookie    string
	UserAgent string
	Proxy     string
	ShowLimit bool
}

func selectActiveAccount() (ToolAccount, error) {
	var acc ToolAccount
	var showLimitVal int
	q := "SELECT id, name, cookie, user_agent, proxy, show_limit FROM ahrefs_accounts WHERE website_id = ? AND status = 'active' ORDER BY last_used_at ASC LIMIT 1"
	err := db.QueryRow(q, currentWebsiteID).Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy, &showLimitVal)
	if err != nil {
		return acc, err
	}
	acc.ShowLimit = showLimitVal == 1
	_, _ = db.Exec("UPDATE ahrefs_accounts SET last_used_at = CURRENT_TIMESTAMP WHERE id = ?", acc.ID)
	return acc, nil
}

func getSessionAssignedAccount(sessionToken string) (ToolAccount, bool) {
	var acc ToolAccount
	var showLimitVal int
	var assignedAccountID sql.NullInt64
	err := db.QueryRow("SELECT assigned_account_id FROM ahrefs_sessions WHERE session_token = ? AND website_id = ?", sessionToken, currentWebsiteID).Scan(&assignedAccountID)
	if err != nil || !assignedAccountID.Valid {
		return acc, false
	}
	err = db.QueryRow("SELECT id, name, cookie, user_agent, proxy, show_limit FROM ahrefs_accounts WHERE id = ? AND website_id = ? AND status = 'active'",
		assignedAccountID.Int64, currentWebsiteID).Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy, &showLimitVal)
	if err != nil {
		return acc, false
	}
	acc.ShowLimit = showLimitVal == 1
	return acc, true
}

func autoAssignNextAccount(sessionToken string) (ToolAccount, error) {
	acc, err := selectActiveAccount()
	if err != nil {
		return acc, err
	}
	_, _ = db.Exec("UPDATE ahrefs_sessions SET assigned_account_id = ? WHERE session_token = ? AND website_id = ?", acc.ID, sessionToken, currentWebsiteID)
	log.Printf("[LB] Assigned account '%s' (ID:%d) to session '%s'", acc.Name, acc.ID, sessionToken)
	return acc, nil
}

func switchToNextAccount(sessionToken string, currentAccID int, currentAccName, username, reason string) (ToolAccount, error) {
	var acc ToolAccount
	var showLimitVal int
	log.Printf("[LB] Rotating out '%s' (ID:%d) | Trigger: %s", currentAccName, currentAccID, reason)
	// Try next higher-ID account
	err := db.QueryRow(
		"SELECT id, name, cookie, user_agent, proxy, show_limit FROM ahrefs_accounts WHERE website_id = ? AND status = 'active' AND id > ? ORDER BY id ASC LIMIT 1",
		currentWebsiteID, currentAccID,
	).Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy, &showLimitVal)
	if err == sql.ErrNoRows {
		// Wrap around
		err = db.QueryRow(
			"SELECT id, name, cookie, user_agent, proxy, show_limit FROM ahrefs_accounts WHERE website_id = ? AND status = 'active' AND id != ? ORDER BY id ASC LIMIT 1",
			currentWebsiteID, currentAccID,
		).Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy, &showLimitVal)
	}
	if err != nil {
		// Reuse same
		err = db.QueryRow(
			"SELECT id, name, cookie, user_agent, proxy, show_limit FROM ahrefs_accounts WHERE website_id = ? AND status = 'active' ORDER BY id ASC LIMIT 1",
			currentWebsiteID,
		).Scan(&acc.ID, &acc.Name, &acc.Cookie, &acc.UserAgent, &acc.Proxy, &showLimitVal)
	}
	if err != nil {
		return acc, fmt.Errorf("no active accounts for website_id %d", currentWebsiteID)
	}
	acc.ShowLimit = showLimitVal == 1
	_, _ = db.Exec("UPDATE ahrefs_accounts SET last_used_at = CURRENT_TIMESTAMP WHERE id = ?", acc.ID)
	if sessionToken != "" {
		_, _ = db.Exec("UPDATE ahrefs_sessions SET assigned_account_id = ? WHERE session_token = ? AND website_id = ?", acc.ID, sessionToken, currentWebsiteID)
	}
	_, _ = db.Exec(
		"INSERT INTO ahrefs_switch_logs (website_id, session_token, username, from_account_id, from_account_name, to_account_id, to_account_name, reason) VALUES (?,?,?,?,?,?,?,?)",
		currentWebsiteID, sessionToken, username, currentAccID, currentAccName, acc.ID, acc.Name, reason,
	)
	log.Printf("[LB] 🔄 Switched '%s'→'%s' for user '%s' | %s", currentAccName, acc.Name, username, reason)
	return acc, nil
}

// ── COOKIE HELPERS ────────────────────────────────────────────────────────────

func captureAPICredentials(body []byte) {
	text := string(body)
	token := ""
	uid := ""
	// Next.js RSC escaped JSON: apiToken\":\"....\"
	if i := strings.Index(text, `apiToken\":\"`); i >= 0 {
		rest := text[i+len(`apiToken\":\"`):]
		if j := strings.Index(rest, `\"`); j > 0 {
			token = rest[:j]
		}
	}
	if token == "" {
		if i := strings.Index(text, `"apiToken":"`); i >= 0 {
			rest := text[i+len(`"apiToken":"`):]
			if j := strings.Index(rest, `"`); j > 0 {
				token = rest[:j]
			}
		}
	}
	if token == "" {
		if i := strings.Index(text, `"api_token":"`); i >= 0 {
			rest := text[i+len(`"api_token":"`):]
			if j := strings.Index(rest, `"`); j > 0 {
				token = rest[:j]
			}
		}
	}
	if i := strings.Index(text, `userId\":\"`); i >= 0 {
		rest := text[i+len(`userId\":\"`):]
		if j := strings.Index(rest, `\"`); j > 0 {
			uid = rest[:j]
		}
	}
	if uid == "" {
		if i := strings.Index(text, `"userId":"`); i >= 0 {
			rest := text[i+len(`"userId":"`):]
			if j := strings.Index(rest, `"`); j > 0 {
				uid = rest[:j]
			}
		}
	}
	if token == "" {
		return
	}
	apiCredMu.Lock()
	cachedAPIToken = token
	if uid != "" {
		cachedAPIUID = uid
	}
	apiCredMu.Unlock()
	log.Printf("[API-AUTH] cached credentials uid=%s token_len=%d", uid, len(token))
}

func ensureAPIAuthHeaders(req *http.Request) {
	if !strings.HasPrefix(req.URL.Path, "/api/v2/") && !strings.HasPrefix(req.URL.Path, "/api/v1/") {
		return
	}
	apiCredMu.RLock()
	token := cachedAPIToken
	uid := cachedAPIUID
	apiCredMu.RUnlock()
	if token == "" {
		return
	}
	if strings.TrimSpace(req.Header.Get("X-API-TOKEN")) == "" {
		req.Header.Set("X-API-TOKEN", token)
	}
	if strings.TrimSpace(req.Header.Get("X-UID")) == "" && uid != "" {
		req.Header.Set("X-UID", uid)
	}
}

func sanitizeCookieHeader(s string) string {
	return strings.TrimSpace(strings.NewReplacer("\r", "", "\n", "", "\x00", "", "\t", " ").Replace(s))
}

func parseCookieFromDB(raw string) string {
	raw = sanitizeCookieHeader(raw)
	if raw == "" {
		return ""
	}
	trimmed := strings.TrimSpace(raw)
	// GoAuto {"referer"?: "...", "cookies":[...]} — referer is optional.
	if strings.HasPrefix(trimmed, "{") {
		var wrap struct {
			Cookies json.RawMessage `json:"cookies"`
		}
		if err := json.Unmarshal([]byte(trimmed), &wrap); err == nil {
			if inner := strings.TrimSpace(string(wrap.Cookies)); strings.HasPrefix(inner, "[") {
				trimmed = inner
			}
		}
	}
	if !strings.HasPrefix(trimmed, "[") {
		// Also dedupe name=value; name=value header strings
		return dedupeCookieHeader(raw)
	}
	var cookies []struct {
		Name     string `json:"name"`
		Value    string `json:"value"`
		Domain   string `json:"domain"`
		HostOnly bool   `json:"hostOnly"`
	}
	if err := json.Unmarshal([]byte(trimmed), &cookies); err != nil {
		return raw
	}
	// Prefer host-only / sas.selleramp.com entries when duplicate names exist.
	// Sending both breaks SellerAmp /api/v2 auth → 401 Unauthorized.
	type scored struct {
		value string
		score int
	}
	best := map[string]scored{}
	skip := map[string]bool{"_ga": true, "_gid": true, "_gat": true}
	for _, c := range cookies {
		if c.Name == "" || skip[c.Name] || strings.HasPrefix(c.Name, "_ga_") {
			continue
		}
		score := 0
		if c.HostOnly {
			score += 2
		}
		d := strings.TrimPrefix(strings.ToLower(c.Domain), ".")
		if d == "sas.selleramp.com" {
			score += 2
		} else if strings.HasSuffix(d, "selleramp.com") {
			score += 1
		}
		prev, ok := best[c.Name]
		if !ok || score >= prev.score {
			best[c.Name] = scored{value: c.Value, score: score}
		}
	}
	// Stable-ish order: session/auth cookies first
	order := []string{"v2.session-token", "_identity-sasend", "advanced-sasend", "wukn", "_csrf-sasend", "v2.csrf-token", "_fp", "_iidt"}
	seen := map[string]bool{}
	parts := make([]string, 0, len(best))
	for _, name := range order {
		if s, ok := best[name]; ok {
			parts = append(parts, name+"="+s.value)
			seen[name] = true
		}
	}
	for name, s := range best {
		if !seen[name] {
			parts = append(parts, name+"="+s.value)
		}
	}
	return strings.Join(parts, "; ")
}

func dedupeCookieHeader(header string) string {
	best := map[string]string{}
	order := []string{}
	for _, part := range strings.Split(header, ";") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		eq := strings.Index(trimmed, "=")
		if eq <= 0 {
			continue
		}
		name := strings.TrimSpace(trimmed[:eq])
		val := strings.TrimSpace(trimmed[eq+1:])
		if name == "" {
			continue
		}
		if _, ok := best[name]; !ok {
			order = append(order, name)
		}
		best[name] = val // last wins for plain headers
	}
	parts := make([]string, 0, len(order))
	for _, name := range order {
		parts = append(parts, name+"="+best[name])
	}
	return strings.Join(parts, "; ")
}

func stripSensitiveCookies(cookieHeader string, cfg Config) string {
	if cookieHeader == "" {
		return ""
	}
	sensitiveSet := make(map[string]bool)
	for _, n := range cfg.SensitiveCookies {
		sensitiveSet[strings.ToLower(n)] = true
	}
	sensitiveSet["ct_session"] = true // Always strip our internal session cookie!
	parts := strings.Split(cookieHeader, ";")
	var kept []string
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		if eqIdx := strings.Index(trimmed, "="); eqIdx != -1 {
			name := strings.ToLower(strings.TrimSpace(trimmed[:eqIdx]))
			if sensitiveSet[name] {
				continue
			}
		}
		kept = append(kept, trimmed)
	}
	return strings.Join(kept, "; ")
}

// ── AUTHENTICATION SYSTEM ─────────────────────────────────────────────────────

func generateOTT() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func realClientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Forwarded-For"); ip != "" {
		return strings.TrimSpace(strings.Split(ip, ",")[0])
	}
	if ip := r.Header.Get("X-Real-IP"); ip != "" {
		return strings.TrimSpace(ip)
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	return host
}

func getAuthenticatedUser(r *http.Request, cfg Config) (string, error) {
	if usesPanelAccountMode(cfg) {
		return panelSessionUsername(r)
	}
	if cfg.BypassAuth || !dbConnected {
		return "local_dev", nil
	}
	cookie, err := r.Cookie("ct_session")
	if err != nil {
		return "", err
	}
	sessionToken := cookie.Value
	if sessionToken == "" {
		return "", fmt.Errorf("empty session token")
	}
	var username string
	var expiresAt time.Time
	err = db.QueryRow(
		"SELECT username, expires_at FROM ahrefs_sessions WHERE session_token = ? AND website_id = ?",
		sessionToken, currentWebsiteID,
	).Scan(&username, &expiresAt)
	if err == sql.ErrNoRows {
		return "", fmt.Errorf("session not found")
	}
	if err != nil {
		return "", fmt.Errorf("db session lookup: %w", err)
	}
	if time.Now().After(expiresAt) {
		_, _ = db.Exec("DELETE FROM ahrefs_sessions WHERE session_token = ? AND website_id = ?", sessionToken, currentWebsiteID)
		return "", fmt.Errorf("session expired")
	}
	return username, nil
}

// ── AUTH HANDSHAKE HANDLER (aMemberPro → Proxy) ──────────────────────────────

func authHandshakeHandler(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	if r.Method != http.MethodPost {
		http.Error(w, "Method Not Allowed", http.StatusMethodNotAllowed)
		return
	}
	var payload struct {
		Username      string        `json:"username"`
		ProductIDsRaw []interface{} `json:"product_ids"`
		ClientIP      string        `json:"client_ip"`
		Timestamp     int64         `json:"timestamp"`
		Signature     string        `json:"signature"`
	}
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "Bad Request: Invalid JSON", http.StatusBadRequest)
		return
	}
	var productIDs []int
	for _, v := range payload.ProductIDsRaw {
		switch n := v.(type) {
		case float64:
			productIDs = append(productIDs, int(n))
		case string:
			if i, err := strconv.Atoi(n); err == nil {
				productIDs = append(productIDs, i)
			}
		}
	}
	if payload.Username == "" || payload.ClientIP == "" || payload.Signature == "" {
		http.Error(w, "Bad Request: Missing required fields", http.StatusBadRequest)
		return
	}

	// Fetch website config from DB
	var dbSecretKey string
	var dbSessionDuration int
	err := db.QueryRow("SELECT secret_key, session_duration FROM ahrefs_websites WHERE id = ?", currentWebsiteID).Scan(&dbSecretKey, &dbSessionDuration)
	if err != nil {
		dbSecretKey = cfg.SecretKey
		dbSessionDuration = cfg.SessionDurationMinutes
	}

	// Verify HMAC-SHA256 signature
	h := hmac.New(sha256.New, []byte(dbSecretKey))
	h.Write([]byte(fmt.Sprintf("%s:%d", payload.Username, payload.Timestamp)))
	expectedSig := hex.EncodeToString(h.Sum(nil))
	if !hmac.Equal([]byte(payload.Signature), []byte(expectedSig)) {
		log.Printf("[HANDSHAKE] ❌ HMAC failed for user=%s website_id=%d secret_len=%d", payload.Username, currentWebsiteID, len(dbSecretKey))
		http.Error(w, "Forbidden: Invalid signature", http.StatusForbidden)
		return
	}
	if time.Now().Unix()-payload.Timestamp > 300 {
		log.Printf("[HANDSHAKE] ❌ timestamp expired user=%s ts=%d now=%d", payload.Username, payload.Timestamp, time.Now().Unix())
		http.Error(w, "Forbidden: Request expired", http.StatusForbidden)
		return
	}
	if db == nil {
		http.Error(w, "Service Unavailable: Database not connected", http.StatusServiceUnavailable)
		return
	}

	// Product authorization check
	var productCount int
	_ = db.QueryRow("SELECT COUNT(*) FROM ahrefs_products WHERE website_id = ?", currentWebsiteID).Scan(&productCount)
	if productCount > 0 && len(productIDs) > 0 {
		hasAccess := false
		rows, err := db.Query("SELECT product_id FROM ahrefs_products WHERE website_id = ?", currentWebsiteID)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var allowedPid string
				if err := rows.Scan(&allowedPid); err == nil {
					for _, userPid := range productIDs {
						if strconv.Itoa(userPid) == allowedPid {
							hasAccess = true
							break
						}
					}
				}
				if hasAccess {
					break
				}
			}
		}
		if !hasAccess {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprintf(w, `{"error":"no_product_access","message":"You do not have an authorized plan."}`)
			return
		}
	} else if productCount > 0 && len(productIDs) == 0 {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, `{"error":"no_product_access","message":"Your account does not have an active plan."}`)
		return
	}

	// Auto-expire custom limits
	_, _ = db.Exec(`UPDATE ahrefs_users SET credit_limit = COALESCE((SELECT default_credit_limit FROM ahrefs_websites WHERE id = ahrefs_users.website_id), 50),
		export_limit = COALESCE((SELECT default_export_limit FROM ahrefs_websites WHERE id = ahrefs_users.website_id), 100000),
		custom_limit_expire_at = NULL WHERE website_id = ? AND custom_limit_expire_at IS NOT NULL AND custom_limit_expire_at < NOW()`, currentWebsiteID)

	// Auto-create user
	var dbStatus string
	err = db.QueryRow("SELECT status FROM ahrefs_users WHERE username = ? AND website_id = ?", payload.Username, currentWebsiteID).Scan(&dbStatus)
	if err == sql.ErrNoRows {
		var defCredits, defExports int
		err = db.QueryRow("SELECT COALESCE(default_credit_limit,50), COALESCE(default_export_limit,100000) FROM ahrefs_websites WHERE id = ?", currentWebsiteID).Scan(&defCredits, &defExports)
		if err != nil {
			defCredits, defExports = 50, 100000
		}
		_, err = db.Exec("INSERT INTO ahrefs_users (username, website_id, credit_limit, export_limit) VALUES (?,?,?,?)", payload.Username, currentWebsiteID, defCredits, defExports)
		if err != nil {
			http.Error(w, "Database error", http.StatusInternalServerError)
			return
		}
		log.Printf("[HANDSHAKE] Auto-created user: %s under website_id %d ✅", payload.Username, currentWebsiteID)
	} else if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	} else if dbStatus == "suspended" {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprintf(w, `{"error":"account_suspended","message":"Your account is suspended. Please contact support."}`)
		return
	}

	// Generate OTT
	ott, err := generateOTT()
	if err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	expires := time.Now().Add(60 * time.Second)
	_, err = db.Exec(
		"INSERT INTO ahrefs_tokens (token, username, client_ip, expires_at, website_id) VALUES (?,?,?,?,?)",
		ott, payload.Username, payload.ClientIP, expires, currentWebsiteID,
	)
	if err != nil {
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	go func() { _, _ = db.Exec("DELETE FROM ahrefs_tokens WHERE expires_at < NOW()") }()

	redirectURL := fmt.Sprintf("%s://%s/access?token=%s",
		cfg.PublicScheme, cfg.PublicHost, url.QueryEscape(ott))
	log.Printf("[HANDSHAKE] ✅ OTT generated for user=%s website_id=%d redirect=%s", payload.Username, currentWebsiteID, redirectURL)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	fmt.Fprintf(w, `{"status":"ok","redirect_url":%q}`, redirectURL)
}

// ── ACCESS HANDLER (OTT → Session Cookie) ────────────────────────────────────

func accessHandler(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	if usesPanelAccountMode(cfg) {
		servePanelAccess(w, r, cfg)
		return
	}
	clientIP := realClientIP(r)
	log.Printf("[ACCESS] hit path=%s query=%s ip=%s website_id=%d db=%v", r.URL.Path, r.URL.RawQuery, clientIP, currentWebsiteID, dbConnected)

	if !dbConnected {
		log.Printf("[ACCESS] ❌ DB offline — cannot redeem OTT")
		renderAccessDeniedPage(w, cfg)
		return
	}
	username := strings.TrimSpace(r.URL.Query().Get("user"))
	token := strings.TrimSpace(r.URL.Query().Get("token"))
	if token == "" {
		log.Printf("[ACCESS] ❌ missing user/token (user_empty=%v token_empty=%v) — open via Member Area Access button", username == "", token == "")
		renderAccessDeniedPage(w, cfg)
		return
	}
	var dbUsername, dbClientIP string
	var expiresAt time.Time
	err := db.QueryRow(
		"SELECT username, client_ip, expires_at FROM ahrefs_tokens WHERE token = ? AND website_id = ?",
		token, currentWebsiteID,
	).Scan(&dbUsername, &dbClientIP, &expiresAt)
	if err == sql.ErrNoRows {
		// Helpful: check if token exists under another website_id
		var otherWID int
		_ = db.QueryRow("SELECT website_id FROM ahrefs_tokens WHERE token = ? LIMIT 1", token).Scan(&otherWID)
		if otherWID > 0 {
			log.Printf("[ACCESS] ❌ token found under website_id=%d but proxy is using website_id=%d (mismatch)", otherWID, currentWebsiteID)
		} else {
			log.Printf("[ACCESS] ❌ token not found for user=%s website_id=%d (expired/used/wrong secret handshake?)", username, currentWebsiteID)
		}
		renderAccessDeniedPage(w, cfg)
		return
	}
	if err != nil {
		log.Printf("[ACCESS] ❌ token lookup error: %v", err)
		renderAccessDeniedPage(w, cfg)
		return
	}
	if time.Now().After(expiresAt) {
		_, _ = db.Exec("DELETE FROM ahrefs_tokens WHERE token = ? AND website_id = ?", token, currentWebsiteID)
		log.Printf("[ACCESS] ❌ token expired for user=%s (expires_at=%s)", username, expiresAt.Format(time.RFC3339))
		renderAccessDeniedPage(w, cfg)
		return
	}
	if username != "" && dbUsername != username {
		log.Printf("[ACCESS] ❌ username mismatch query=%s token_user=%s", username, dbUsername)
		renderAccessDeniedPage(w, cfg)
		return
	}
	username = dbUsername
	_, _ = db.Exec("DELETE FROM ahrefs_tokens WHERE token = ? AND website_id = ?", token, currentWebsiteID)

	// Generate session token
	sessionBytes := make([]byte, 32)
	if _, err := rand.Read(sessionBytes); err != nil {
		http.Error(w, "Internal Server Error", http.StatusInternalServerError)
		return
	}
	sessionToken := hex.EncodeToString(sessionBytes)
	var sessionDuration int
	err = db.QueryRow("SELECT COALESCE(NULLIF(session_duration, ''), 120) FROM ahrefs_websites WHERE id = ?", currentWebsiteID).Scan(&sessionDuration)
	if err != nil {
		sessionDuration = cfg.SessionDurationMinutes
	}
	sessionExpiry := time.Now().Add(time.Duration(sessionDuration) * time.Minute)

	_, err = db.Exec(
		"INSERT INTO ahrefs_sessions (session_token, username, client_ip, expires_at, website_id) VALUES (?,?,?,?,?)",
		sessionToken, username, dbClientIP, sessionExpiry, currentWebsiteID,
	)
	if err != nil {
		log.Printf("[ACCESS] ❌ session insert failed: %v", err)
		http.Error(w, "Database error", http.StatusInternalServerError)
		return
	}
	// Auto-assign account
	if _, assignErr := autoAssignNextAccount(sessionToken); assignErr != nil {
		log.Printf("[ACCESS] ⚠️ No active accounts for website_id=%d: %v", currentWebsiteID, assignErr)
	}
	// Log login
	_, _ = db.Exec(
		"INSERT INTO ahrefs_login_logs (website_id, username, client_ip, user_agent, logged_in_at) VALUES (?,?,?,?,NOW())",
		currentWebsiteID, username, clientIP, r.Header.Get("User-Agent"),
	)

	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     "ct_session",
		Value:    sessionToken,
		Path:     "/",
		Expires:  sessionExpiry,
		HttpOnly: true,
		Secure:   isHTTPS,
		// Lax: required so member-area → /access cross-site navigation can set/use the session cookie
		SameSite: http.SameSiteLaxMode,
	})
	homePath := cfg.HomePath
	if homePath == "" {
		homePath = "/"
	}
	log.Printf("[ACCESS] ✅ session OK user=%s website_id=%d → %s", username, currentWebsiteID, homePath)
	http.Redirect(w, r, homePath, http.StatusFound)
}

// ── USER LIMITS API ───────────────────────────────────────────────────────────

func userLimitsAPIHandler(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Cookie")
	w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusOK)
		return
	}
	currentUser, err := getAuthenticatedUser(r, cfg)
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		json.NewEncoder(w).Encode(map[string]interface{}{"error": "unauthorized", "message": err.Error()})
		return
	}
	var creditLimit, exportLimit int
	var showLimitVal int
	var assignedAccountID sql.NullInt64
	err = db.QueryRow("SELECT credit_limit, export_limit FROM ahrefs_users WHERE username = ? AND website_id = ?", currentUser, currentWebsiteID).Scan(&creditLimit, &exportLimit)
	if err == sql.ErrNoRows {
		creditLimit, exportLimit = 50, 100000
	}
	var creditUsed int
	_ = db.QueryRow("SELECT COUNT(*) FROM ahrefs_credit_logs WHERE username = ? AND website_id = ? AND DATE(timestamp) = CURDATE()", currentUser, currentWebsiteID).Scan(&creditUsed)
	var exportUsed int
	_ = db.QueryRow("SELECT COALESCE(SUM(rows_count),0) FROM ahrefs_export_logs WHERE username = ? AND website_id = ?", currentUser, currentWebsiteID).Scan(&exportUsed)
	showLimit := true
	if cookie, errC := r.Cookie("ct_session"); errC == nil {
		_ = db.QueryRow("SELECT assigned_account_id FROM ahrefs_sessions WHERE session_token = ? AND website_id = ?", cookie.Value, currentWebsiteID).Scan(&assignedAccountID)
	}
	if assignedAccountID.Valid {
		_ = db.QueryRow("SELECT show_limit FROM ahrefs_accounts WHERE id = ? AND website_id = ?", assignedAccountID.Int64, currentWebsiteID).Scan(&showLimitVal)
		showLimit = showLimitVal == 1
	}

	creditLabel, exportLabel := cfg.CreditLabel, cfg.ExportLabel
	if creditLabel == "" {
		creditLabel = "Credits"
	}

	json.NewEncoder(w).Encode(map[string]interface{}{
		"show_limit":     showLimit,
		"username":       currentUser,
		"credit_limit":   creditLimit,
		"credit_used":    creditUsed,
		"export_limit":   exportLimit,
		"export_used":    exportUsed,
		"credit_label":   creditLabel,
		"export_label":   exportLabel,
		"tool_name":      cfg.ToolName,
		"disable_export": cfg.DisableExportTracking,
	})
}

// ── ROTATE SESSION HANDLER ────────────────────────────────────────────────────

func rotateSessionHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	if !dbConnected {
		fmt.Fprint(w, `{"status":"ok","switched_to":"Local Dev","id":1}`)
		return
	}
	cookie, err := r.Cookie("ct_session")
	if err != nil || cookie.Value == "" {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"error":"unauthorized"}`)
		return
	}
	sessionToken := cookie.Value
	activeAcc, found := getSessionAssignedAccount(sessionToken)
	if !found {
		var errSelect error
		activeAcc, errSelect = selectActiveAccount()
		if errSelect != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			fmt.Fprint(w, `{"error":"no_active_accounts"}`)
			return
		}
	}
	reason := r.URL.Query().Get("reason")
	if reason == "" {
		reason = "client-side watchdog trigger"
	}
	var currentUser string
	err = db.QueryRow("SELECT username FROM ahrefs_sessions WHERE session_token = ? AND website_id = ?", sessionToken, currentWebsiteID).Scan(&currentUser)
	if err != nil {
		currentUser = "unknown"
	}
	nextAcc, switchErr := switchToNextAccount(sessionToken, activeAcc.ID, activeAcc.Name, currentUser, reason)
	if switchErr != nil {
		w.WriteHeader(http.StatusServiceUnavailable)
		fmt.Fprintf(w, `{"error":"no_other_accounts","message":"%v"}`, switchErr)
		return
	}
	fmt.Fprintf(w, `{"status":"ok","switched_to":"%s","id":%d}`, nextAcc.Name, nextAcc.ID)
}

// ── ERROR PAGE RENDERERS ──────────────────────────────────────────────────────

func renderAccessDeniedPage(w http.ResponseWriter, cfg Config) {
	writeLightCard(w, http.StatusForbidden, lightCard{
		Title:   "Access Denied",
		Heading: "Access Denied",
		Message: "You cannot open Tools directly. Open it again from your access link.",
		Footer:  "Your session ended or this browser is not authorized",
		// Retry the SAME URL with ?__tm_s= from sessionStorage (do not send users home —
		// that dropped /sas/lookup searches after a dead orphan ct_session).
		ExtraScript: `<script>(function(){try{var t=sessionStorage.getItem("` + tmSessionStorageKey + `")||"";if(!t)return;var u=new URL(location.href);if(u.searchParams.get("__tm_s")===t){sessionStorage.removeItem("tm_ct_retry");return;}if(sessionStorage.getItem("tm_ct_retry"))return;sessionStorage.setItem("tm_ct_retry","1");u.searchParams.set("__tm_s",t);location.replace(u.pathname+u.search+u.hash);}catch(e){}})();</script>`,
	})
}

func renderNoActiveAccountsPage(w http.ResponseWriter, cfg Config) {
	writeLightCard(w, http.StatusServiceUnavailable, lightCard{
		Title:   "Temporarily Unavailable",
		Heading: "Temporarily Unavailable",
		Message: "Tools is temporarily unavailable. Please try again in a few minutes.",
		Footer:  "Open this tool again from your access link",
	})
}

func renderLimitReachedPage(w http.ResponseWriter, limitType string, cfg Config) {
	title := "Daily Limit Reached"
	msg := "You have used up your daily limit for Tools. Your limit resets at midnight (12:00 AM IST)."
	if limitType == "export" {
		title = "Export Limit Reached"
		msg = "You have reached your export limit for Tools. Please contact support to increase your limit."
	}
	writeLightCard(w, http.StatusForbidden, lightCard{
		Title:   title,
		Heading: title,
		Message: msg,
		Footer:  "Open this tool again from your access link later",
	})
}

// ── PROXY SYSTEM (Database with Local fallback) ──────────────────────────────

// parseProxyString converts any proxy string format to *url.URL.
// Supported formats:
//
//	socks5://user:pass@host:port
//	http://user:pass@host:port  (or https://)
//	host:port:user:pass         (shorthand, assumed SOCKS5)
//	host:port                   (no auth, assumed SOCKS5)
func parseProxyString(s string) *url.URL {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

	// Already has a scheme
	if strings.Contains(s, "://") {
		u, err := url.Parse(s)
		if err != nil {
			return nil
		}
		scheme := strings.ToLower(u.Scheme)
		if scheme != "socks5" && scheme != "socks5h" && scheme != "http" && scheme != "https" {
			log.Printf("[PROXY] Unknown proxy scheme '%s' — skipping", scheme)
			return nil
		}
		return u
	}

	// Shorthand: host:port:user:pass  OR  host:port
	parts := strings.SplitN(s, ":", 4)
	switch len(parts) {
	case 2: // host:port — no auth
		raw := fmt.Sprintf("socks5://%s:%s", parts[0], parts[1])
		u, _ := url.Parse(raw)
		return u
	case 4: // host:port:user:pass
		raw := fmt.Sprintf("socks5://%s:%s@%s:%s",
			url.QueryEscape(parts[2]),
			url.QueryEscape(parts[3]),
			parts[0], parts[1])
		u, _ := url.Parse(raw)
		return u
	}
	log.Printf("[PROXY] Unrecognized proxy format '%s' — skipping", s)
	return nil
}

var (
	currentProxy    *url.URL
	currentProxyStr string
	proxyMu         sync.RWMutex
)

func loadProxyFromDB() *url.URL {
	if !dbConnected || db == nil {
		return nil
	}
	var proxyStr string
	err := db.QueryRow("SELECT COALESCE(proxy, '') FROM ahrefs_websites WHERE id = ?", currentWebsiteID).Scan(&proxyStr)
	if err != nil || proxyStr == "" {
		proxyMu.Lock()
		currentProxy = nil
		currentProxyStr = ""
		proxyMu.Unlock()
		return nil
	}

	proxyMu.RLock()
	cached := currentProxyStr
	proxyMu.RUnlock()
	if cached == proxyStr && currentProxy != nil {
		return currentProxy
	}

	parsed := parseProxyString(proxyStr) // handles all formats
	if parsed == nil {
		return nil
	}

	proxyMu.Lock()
	currentProxy = parsed
	currentProxyStr = proxyStr
	proxyMu.Unlock()
	log.Printf("[PROXY] Loaded website-level proxy from DB: %s://%s ✅", parsed.Scheme, parsed.Host)
	return parsed
}

func getProxy() *url.URL { return loadProxyFromDB() }

// ── PROXY DIALERS ─────────────────────────────────────────────────────────────

func dialThroughProxy(ctx context.Context, targetAddr string, proxyURL *url.URL) (net.Conn, error) {
	switch strings.ToLower(proxyURL.Scheme) {
	case "socks5", "socks5h":
		return dialThroughSocks5(ctx, targetAddr, proxyURL)
	case "http", "https":
		return dialThroughHTTPProxy(ctx, targetAddr, proxyURL)
	default:
		return nil, fmt.Errorf("unsupported proxy scheme: %s", proxyURL.Scheme)
	}
}

func dialThroughSocks5(ctx context.Context, targetAddr string, proxyURL *url.URL) (net.Conn, error) {
	var auth *proxy.Auth
	if proxyURL.User != nil {
		pass, _ := proxyURL.User.Password()
		auth = &proxy.Auth{User: proxyURL.User.Username(), Password: pass}
	}
	proxyHost := proxyURL.Host
	if !strings.Contains(proxyHost, ":") {
		proxyHost += ":1080"
	}
	baseDialer := &net.Dialer{Timeout: 20 * time.Second}
	socks5Dialer, err := proxy.SOCKS5("tcp", proxyHost, auth, baseDialer)
	if err != nil {
		return nil, fmt.Errorf("socks5 dialer init: %w", err)
	}
	if cd, ok := socks5Dialer.(proxy.ContextDialer); ok {
		return cd.DialContext(ctx, "tcp", targetAddr)
	}
	return socks5Dialer.Dial("tcp", targetAddr)
}

func dialThroughHTTPProxy(ctx context.Context, targetAddr string, proxyURL *url.URL) (net.Conn, error) {
	proxyHost := proxyURL.Host
	if !strings.Contains(proxyHost, ":") {
		if proxyURL.Scheme == "https" {
			proxyHost += ":443"
		} else {
			proxyHost += ":80"
		}
	}
	conn, err := (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", proxyHost)
	if err != nil {
		return nil, fmt.Errorf("connect to HTTP proxy: %w", err)
	}
	connectLine := fmt.Sprintf("CONNECT %s HTTP/1.1\r\nHost: %s\r\n", targetAddr, targetAddr)
	if proxyURL.User != nil {
		pass, _ := proxyURL.User.Password()
		creds := base64.StdEncoding.EncodeToString([]byte(proxyURL.User.Username() + ":" + pass))
		connectLine += "Proxy-Authorization: Basic " + creds + "\r\n"
	}
	connectLine += "\r\n"
	if _, err := conn.Write([]byte(connectLine)); err != nil {
		conn.Close()
		return nil, err
	}
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil {
		conn.Close()
		return nil, err
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		conn.Close()
		return nil, fmt.Errorf("HTTP proxy CONNECT refused: %s", resp.Status)
	}
	return conn, nil
}

// ── CHROME TLS FINGERPRINT TRANSPORT ─────────────────────────────────────────

type uTLSConn struct{ *utls.UConn }

func (c *uTLSConn) ConnectionState() tls.ConnectionState {
	cs := c.UConn.ConnectionState()
	return tls.ConnectionState{
		Version: cs.Version, HandshakeComplete: cs.HandshakeComplete,
		DidResume: cs.DidResume, CipherSuite: cs.CipherSuite,
		NegotiatedProtocol: cs.NegotiatedProtocol, ServerName: cs.ServerName,
	}
}

type contextKey string

const proxyContextKey contextKey = "account_proxy"

func dialChrome(ctx context.Context, addr string) (*uTLSConn, error) {
	host, _, _ := net.SplitHostPort(addr)
	var tcpConn net.Conn
	var err error
	var px *url.URL
	if ctxPx, ok := ctx.Value(proxyContextKey).(string); ok && ctxPx != "" {
		px = parseProxyString(ctxPx)
	}
	if px == nil {
		px = getProxy()
	}
	if px != nil {
		tcpConn, err = dialThroughProxy(ctx, addr, px)
		if err != nil {
			return nil, fmt.Errorf("proxy dial %s: %w", px.Host, err)
		}
	} else {
		tcpConn, err = (&net.Dialer{Timeout: 20 * time.Second}).DialContext(ctx, "tcp", addr)
		if err != nil {
			return nil, fmt.Errorf("TCP dial: %w", err)
		}
	}
	uConn := utls.UClient(tcpConn, &utls.Config{ServerName: host, InsecureSkipVerify: false}, utls.HelloChrome_120)
	if err := uConn.HandshakeContext(ctx); err != nil {
		tcpConn.Close()
		return nil, fmt.Errorf("uTLS handshake: %w", err)
	}
	return &uTLSConn{uConn}, nil
}

type roundTripper struct {
	h2 *http2.Transport
	h1 *http.Transport
}

func (rt *roundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	// HTTP/2 forbids Connection/Upgrade; nginx often attaches Connection: upgrade.
	req.Header.Del("Connection")
	req.Header.Del("Upgrade")
	req.Header.Del("Proxy-Connection")
	req.Header.Del("Keep-Alive")
	req.Header.Del("TE")
	req.Header.Del("Trailer")
	req.Header.Del("Transfer-Encoding")
	if px, ok := req.Context().Value(proxyContextKey).(string); ok && strings.TrimSpace(px) != "" {
		if rt.h1 != nil {
			rt.h1.CloseIdleConnections()
		}
		if rt.h2 != nil {
			rt.h2.CloseIdleConnections()
		}
	}
	addr := req.URL.Host
	if !strings.Contains(addr, ":") {
		if req.URL.Scheme == "https" {
			addr += ":443"
		} else {
			addr += ":80"
		}
	}
	conn, err := dialChrome(req.Context(), addr)
	if err != nil {
		return nil, err
	}
	proto := conn.ConnectionState().NegotiatedProtocol
	if proto == "h2" {
		return rt.h2.RoundTripOpt(req, http2.RoundTripOpt{})
	}
	return rt.h1.RoundTrip(req)
}

func buildChromeHTTPClient() *http.Client {
	dialTLS := func(ctx context.Context, network, addr string) (net.Conn, error) { return dialChrome(ctx, addr) }
	h1 := &http.Transport{
		DialTLSContext: dialTLS, MaxIdleConns: 100, MaxIdleConnsPerHost: 10,
		IdleConnTimeout: 90 * time.Second, TLSHandshakeTimeout: 20 * time.Second,
		DisableCompression: false, ForceAttemptHTTP2: false,
	}
	h2 := &http2.Transport{
		DialTLSContext: func(ctx context.Context, network, addr string, _ *tls.Config) (net.Conn, error) {
			return dialChrome(ctx, addr)
		}, DisableCompression: false,
	}
	return &http.Client{
		Transport:     &roundTripper{h2: h2, h1: h1},
		Timeout:       120 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse },
	}
}

var httpClient = buildChromeHTTPClient()

// ── URL REWRITING HELPERS ─────────────────────────────────────────────────────

// normalizeSellerAmpPath collapses Next.js /r/sas/* onto Yii /sas/* for comparison only.
func normalizeSellerAmpPath(path string) string {
	if path == "/r/sas" {
		return "/sas"
	}
	if strings.HasPrefix(path, "/r/sas/") {
		return "/sas/" + strings.TrimPrefix(path, "/r/sas/")
	}
	return path
}

// sellerAmpUpstreamPath picks the path SellerAmp serves today.
// Yii /sas/lookup 302s to Next /r/sas/lookup with Set-Cookie; if we request /sas
// (or normalize /r→/sas on follow) we bounce forever and show Temporarily Unavailable.
func sellerAmpUpstreamPath(path string) string {
	switch {
	case path == "/r/sas" || strings.HasPrefix(path, "/r/sas/"):
		return path
	case path == "/sas/lookup" || strings.HasPrefix(path, "/sas/lookup/"):
		return "/r/sas/lookup" + strings.TrimPrefix(path, "/sas/lookup")
	case path == "/sas/history" || strings.HasPrefix(path, "/sas/history/"):
		return "/r/sas/history" + strings.TrimPrefix(path, "/sas/history")
	case path == "/sas" || path == "/sas/":
		return "/r/sas/lookup"
	default:
		return path
	}
}

func sellerAmpHomePath(cfg Config) string {
	if strings.TrimSpace(cfg.HomePath) != "" {
		return cfg.HomePath
	}
	return "/sas/lookup"
}

func isSellerAmpAuthLocation(loc string) bool {
	lower := strings.ToLower(loc)
	// Do NOT match every /r/api/auth/* — NextAuth session checks are normal.
	return strings.Contains(lower, "/r/api/auth/session/sign-out") ||
		strings.Contains(lower, "/r/api/auth/signin") ||
		strings.Contains(lower, "/api/auth/signin") ||
		strings.Contains(lower, "/site/login") ||
		strings.Contains(lower, "/site/logout")
}

// allowExtensionFraming lets the SAS Chrome extension iframe load this host.
// Middleware used to set X-Frame-Options: SAMEORIGIN which Chrome shows as
// "seller… refused to connect" inside the extension panel.
func allowExtensionFraming(w http.ResponseWriter) {
	w.Header().Del("X-Frame-Options")
	w.Header().Set("Content-Security-Policy", "frame-ancestors 'self' chrome-extension: *")
}

// breakSellerAmpAuthLocation maps login/sign-out Locations to home.
// Never bounce back to returnUrl — that caused ERR_TOO_MANY_REDIRECTS on
// /sas/lookup?SasLookup[search_term]=… (login → lookup → login …).
func breakSellerAmpAuthLocation(loc, publicScheme, publicHost string, cfg Config) string {
	if !isSellerAmpAuthLocation(loc) {
		return loc
	}
	out := fmt.Sprintf("%s://%s%s", publicScheme, publicHost, sellerAmpHomePath(cfg))
	log.Printf("[PROXY] broke auth redirect → %s (was %s)", out, clipLog(loc, 120))
	return out
}

func clipLog(s string, n int) string {
	if n < 1 || len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// sellerAmpSameResourceRedirect is true when Location points at the same path+query
// we just requested (self-redirect loop after domain rewrite).
func sellerAmpSameResourceRedirect(r *http.Request, loc, publicHost string) bool {
	if r == nil || strings.TrimSpace(loc) == "" {
		return false
	}
	u, err := url.Parse(loc)
	if err != nil {
		return false
	}
	if u.Host != "" {
		host := strings.ToLower(panelHostOnly(u.Host))
		ph := strings.ToLower(panelHostOnly(publicHost))
		reqHost := strings.ToLower(panelHostOnly(r.Host))
		if host != ph && host != reqHost && !strings.HasSuffix(host, "."+ph) {
			return false
		}
	}
	reqPath := normalizeSellerAmpPath(r.URL.Path)
	locPath := normalizeSellerAmpPath(u.Path)
	if reqPath != locPath {
		return false
	}
	return u.RawQuery == r.URL.RawQuery
}

// sellerAmpSelfPathRedirect is true when Location path matches the request path
// (query may differ). GET self-path 3xx is the usual ERR_TOO_MANY_REDIRECTS on
// /sas/lookup searches when upstream keeps bouncing the browser.
func sellerAmpSelfPathRedirect(r *http.Request, loc, publicHost string) bool {
	if r == nil || strings.TrimSpace(loc) == "" {
		return false
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	u, err := url.Parse(loc)
	if err != nil {
		return false
	}
	if u.Host != "" {
		host := strings.ToLower(panelHostOnly(u.Host))
		ph := strings.ToLower(panelHostOnly(publicHost))
		reqHost := strings.ToLower(panelHostOnly(r.Host))
		if host != ph && host != reqHost && !strings.HasSuffix(host, "."+ph) {
			return false
		}
	}
	return normalizeSellerAmpPath(r.URL.Path) == normalizeSellerAmpPath(u.Path)
}

// mergeSetCookieHeader applies upstream Set-Cookie values into a Cookie request header.
func mergeSetCookieHeader(cookieHeader string, setCookies []string) string {
	best := map[string]string{}
	order := []string{}
	add := func(name, value string, drop bool) {
		name = strings.TrimSpace(name)
		if name == "" {
			return
		}
		if drop {
			delete(best, name)
			return
		}
		if _, ok := best[name]; !ok {
			order = append(order, name)
		}
		best[name] = value
	}
	for _, part := range strings.Split(cookieHeader, ";") {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		eq := strings.Index(trimmed, "=")
		if eq <= 0 {
			continue
		}
		add(trimmed[:eq], trimmed[eq+1:], false)
	}
	for _, sc := range setCookies {
		sc = strings.TrimSpace(sc)
		if sc == "" {
			continue
		}
		first, attrs, _ := strings.Cut(sc, ";")
		eq := strings.Index(first, "=")
		if eq <= 0 {
			continue
		}
		name := strings.TrimSpace(first[:eq])
		value := first[eq+1:]
		drop := false
		for _, attr := range strings.Split(attrs, ";") {
			a := strings.TrimSpace(strings.ToLower(attr))
			if a == "max-age=0" || strings.HasPrefix(a, "expires=thu, 01 jan 1970") {
				drop = true
				break
			}
		}
		add(name, value, drop)
	}
	parts := make([]string, 0, len(best))
	seen := map[string]bool{}
	for _, name := range order {
		if v, ok := best[name]; ok {
			parts = append(parts, name+"="+v)
			seen[name] = true
		}
	}
	for name, v := range best {
		if !seen[name] {
			parts = append(parts, name+"="+v)
		}
	}
	return strings.Join(parts, "; ")
}

func stripHopByHopAndForwarded(h http.Header) {
	for _, name := range []string{
		"Connection", "Upgrade", "Proxy-Connection", "Keep-Alive", "TE", "Trailer",
		"Transfer-Encoding", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto",
		"X-Forwarded-Port", "X-Forwarded-Ssl", "X-Real-IP", "Forwarded",
		"True-Client-IP", "CF-Connecting-IP", "CF-Ray", "CF-Visitor", "CDN-Loop",
		"X-Device-Fp", "X-Device-Proof",
	} {
		h.Del(name)
	}
}

// resolveSellerAmpFollowURL maps a Location (possibly rewritten to our public host)
// back to an absolute sas.selleramp.com URL for a server-side follow.
func resolveSellerAmpFollowURL(current url.URL, loc, publicHost string, target *url.URL) (*url.URL, error) {
	loc = strings.TrimSpace(loc)
	if loc == "" || target == nil {
		return nil, fmt.Errorf("empty location")
	}
	ref, err := url.Parse(loc)
	if err != nil {
		return nil, err
	}
	next := current.ResolveReference(ref)
	ph := strings.ToLower(panelHostOnly(publicHost))
	nh := strings.ToLower(panelHostOnly(next.Host))
	if nh == "" || nh == ph || strings.HasSuffix(nh, "."+ph) {
		next.Scheme = target.Scheme
		next.Host = target.Host
	}
	// Keep /r/sas/* as-is — normalizing back to /sas recreates the lookup bounce loop.
	return next, nil
}

func persistPanelAccountCookieHeader(cfg Config, accountID int, cookieHeader string) {
	if !usesPanelAccountMode(cfg) || accountID <= 0 || strings.TrimSpace(cookieHeader) == "" {
		return
	}
	db, err := openPanelDB(cfg)
	if err != nil {
		return
	}
	if _, err := db.Exec(`UPDATE accounts SET cookie=? WHERE id=?`, cookieHeader, accountID); err != nil {
		log.Printf("[PANEL] cookie persist failed id=%d: %v", accountID, err)
	}
}

func renderSellerAmpAuthRecovery(w http.ResponseWriter, r *http.Request, cfg Config, sessionToken string, activeAcc ToolAccount, currentUser string) {
	home := sellerAmpHomePath(cfg)
	switched := false
	nextName := ""
	if usesPanelAccountMode(cfg) && sessionToken != "" {
		if next, err := panelSwitchAccount(cfg, sessionToken, activeAcc.ID); err == nil {
			switched = true
			nextName = next.Name
		}
	} else if dbConnected && sessionToken != "" && activeAcc.ID > 0 {
		if next, err := switchToNextAccount(sessionToken, activeAcc.ID, activeAcc.Name, currentUser, "selleramp_auth_redirect"); err == nil {
			switched = true
			nextName = next.Name
		}
	}
	if switched {
		msg := "Account session expired. Switching accounts..."
		if nextName != "" {
			msg = "Account session expired. Switching to " + nextName + "..."
		}
		writeLightCard(w, http.StatusOK, lightCard{
			Title:    "Switching account",
			Heading:  "Switching account",
			Message:  msg,
			Badge:    "Trying another account",
			Footer:   "This keeps trying until an account is available",
			Spin:     true,
			Redirect: home,
		})
		return
	}
	writeLightCard(w, http.StatusOK, lightCard{
		Title:   "Temporarily Unavailable",
		Heading: "Temporarily Unavailable",
		Message: "Tools is temporarily unavailable. Please try again in a few minutes.",
		Footer:  "Open this tool again from your access link",
	})
}

// buildDomainReplacements creates a list of old→new domain pairs for HTML rewriting.
func buildDomainReplacements(publicScheme, publicHost string, cfg Config) [][2]string {
	targetParsed, _ := url.Parse(cfg.TargetURL)
	cdnParsed, _ := url.Parse(cfg.CDNURL)
	publicBase := fmt.Sprintf("%s://%s", publicScheme, publicHost)
	var pairs [][2]string
	// Custom extension install (never send users to Chrome Web Store)
	pairs = append(pairs,
		[2]string{"https://selleramp.com/extension", publicBase + "/ext-install"},
		[2]string{"http://selleramp.com/extension", publicBase + "/ext-install"},
		[2]string{"https://www.selleramp.com/extension", publicBase + "/ext-install"},
		[2]string{"http://www.selleramp.com/extension", publicBase + "/ext-install"},
		[2]string{publicBase + "/extension", publicBase + "/ext-install"},
		[2]string{"/extension\"", "/ext-install\""},
		[2]string{"/extension'", "/ext-install'"},
		[2]string{`href="/extension"`, `href="/ext-install"`},
		[2]string{`href='/extension'`, `href='/ext-install'`},
	)
	if targetParsed != nil {
		pairs = append(pairs, [2]string{"https://" + targetParsed.Host, publicBase})
		pairs = append(pairs, [2]string{"http://" + targetParsed.Host, publicBase})
	}
	if cdnParsed != nil {
		pairs = append(pairs, [2]string{"https://" + cdnParsed.Host, publicBase + "/cdn-proxy"})
		pairs = append(pairs, [2]string{"http://" + cdnParsed.Host, publicBase + "/cdn-proxy"})
	}
	for i, extra := range cfg.ExtraCDNDomains {
		extra = strings.TrimPrefix(strings.TrimPrefix(extra, "https://"), "http://")
		extra = strings.Split(extra, "/")[0]
		pairs = append(pairs, [2]string{"https://" + extra, fmt.Sprintf("%s/extra-cdn-%d", publicBase, i)})
		pairs = append(pairs, [2]string{"http://" + extra, fmt.Sprintf("%s/extra-cdn-%d", publicBase, i)})
	}
	// Also replace raw hostnames to handle Javascript comparisons (e.g. location.host == 'members.helium10.com')
	if targetParsed != nil {
		pairs = append(pairs, [2]string{targetParsed.Host, publicHost})
	}
	for i, extra := range cfg.ExtraCDNDomains {
		extra = strings.TrimPrefix(strings.TrimPrefix(extra, "https://"), "http://")
		extra = strings.Split(extra, "/")[0]
		pairs = append(pairs, [2]string{extra, fmt.Sprintf("%s/extra-cdn-%d", publicHost, i)})
	}
	// Prefer Yii /sas routes over Next.js /r/sas (avoids NextAuth bounce loops)
	pairs = append(pairs, [2]string{"/r/sas/", "/sas/"})
	pairs = append(pairs, [2]string{`"/r/sas/`, `"/sas/`})
	pairs = append(pairs, [2]string{`'/r/sas/`, `'/sas/`})
	return pairs
}

func rewriteBody(body []byte, pairs [][2]string) []byte {
	for _, pair := range pairs {
		body = bytes.ReplaceAll(body, []byte(pair[0]), []byte(pair[1]))
	}
	return body
}

// ── CLIENT-SIDE PATCHER SCRIPT ────────────────────────────────────────────────

func patcherScript(cfg Config) string {
	targetParsed, _ := url.Parse(cfg.TargetURL)
	cdnParsed, _ := url.Parse(cfg.CDNURL)
	targetHost := ""
	if targetParsed != nil {
		targetHost = targetParsed.Host
	}
	cdnHost := ""
	if cdnParsed != nil {
		cdnHost = cdnParsed.Host
	}

	// Build JS blocked list from config
	var blockedListJS strings.Builder
	for _, p := range cfg.BlockedPaths {
		blockedListJS.WriteString(fmt.Sprintf("%q,", p))
	}
	for _, p := range cfg.BlockedPrefixes {
		blockedListJS.WriteString(fmt.Sprintf("%q,", p))
	}
	homePath := cfg.HomePath
	if homePath == "" {
		homePath = "/"
	}

	// Build watchdog triggers
	var triggerChecks strings.Builder
	for _, trigger := range cfg.WatchdogTriggers {
		triggerChecks.WriteString(fmt.Sprintf("if(txt.includes(%q)){isTrigger=true;reason=%q;}\n", trigger, trigger[:min(20, len(trigger))]))
	}

	// Build extra CDN domain replacements for XHR/fetch patching.
	// Each extra CDN domain gets proxied through /extra-cdn-N/ on our server.
	var extraCDNJS strings.Builder
	extraCDNJS.WriteString("[")
	for i, extra := range cfg.ExtraCDNDomains {
		extraClean := strings.TrimPrefix(strings.TrimPrefix(extra, "https://"), "http://")
		extraClean = strings.Split(extraClean, "/")[0]
		proxyPath := fmt.Sprintf("/extra-cdn-%d", i)
		extraCDNJS.WriteString(fmt.Sprintf(`["https://%s",%q],["http://%s",%q],`, extraClean, proxyPath, extraClean, proxyPath))
	}
	extraCDNJS.WriteString("]")

	return fmt.Sprintf(`<script>
(function() {
    var T = '%s', C = '%s', O = window.location.origin;
    var HOME = '%s';
    var BLOCKED = [%s];
    // Extra CDN domains proxied through our server (fixes CORS on external APIs)
    var EXTRA = %s;

    // ── Watchdog: Auto-rotate account on session drop ──
    var watchdogDone = false;
    function checkWatchdog() {
        if (watchdogDone) return;
        var txt = document.body ? document.body.innerHTML || '' : '';
        var isTrigger = false, reason = '';
        %s
        if (isTrigger) {
            watchdogDone = true;
            var over = document.createElement('div');
            over.style.cssText = 'position:fixed;top:0;left:0;width:100vw;height:100vh;background:#0f172a;color:#fff;z-index:99999999;display:flex;flex-direction:column;align-items:center;justify-content:center;font-family:sans-serif;gap:16px;';
            over.innerHTML = '<div style="border:4px solid #f8fafc;border-top-color:#4f46e5;border-radius:50%%;width:40px;height:40px;"></div><span>Reconnecting... Please wait</span>';
            document.body.appendChild(over);
            fetch('/api/rotate-session?reason=' + encodeURIComponent(reason))
            .then(function() { setTimeout(function() { window.location.href = HOME; }, 1200); })
            .catch(function() { setTimeout(function() { window.location.href = HOME; }, 1200); });
        }
    }
    if (%s) { setTimeout(checkWatchdog, 1000); setInterval(checkWatchdog, 4000); }

    // ── Link rewriter ──
    function rewriteLinks() {
        document.querySelectorAll('a[href*="'+T+'"]').forEach(function(a) {
            var h = a.href.replace('https://'+T, O).replace('http://'+T, O);
            if (a.href !== h) a.href = h;
        });
    }
    rewriteLinks();
    setInterval(rewriteLinks, 200);

    function patchURL(u) {
        if (typeof u !== 'string') return u;
        u = u.replace('https://'+T, O).replace('http://'+T, O);
        if (C) u = u.replace('https://'+C, O+'/cdn-proxy').replace('http://'+C, O+'/cdn-proxy');
        for (var e=0; e<EXTRA.length; e++) u = u.replace(EXTRA[e][0], O+EXTRA[e][1]);
        return u;
    }

    // ── XHR patch ──
    var xo = XMLHttpRequest.prototype.open;
    XMLHttpRequest.prototype.open = function(m, u) {
        return xo.apply(this, [m, patchURL(u)].concat(Array.prototype.slice.call(arguments, 2)));
    };

    // ── Fetch patch ──
    var fo = window.fetch;
    window.fetch = function(inp, init) {
        if (typeof inp === 'string') inp = patchURL(inp);
        else if (inp instanceof Request) inp = new Request(patchURL(inp.url), inp);
        return fo(inp, init);
    };

    // ── WebSocket patch ──
    // Rewrites wss://target-domain/... → wss://our-proxy/...
    var OrigWebSocket = window.WebSocket;
    function patchWsURL(u) {
        if (typeof u !== 'string') return u;
        var isWss = u.indexOf('wss://') === 0;
        var isWs  = u.indexOf('ws://') === 0;
        if (!isWss && !isWs) return u;
        var asHttp = u.replace(/^wss:\/\//, 'https://').replace(/^ws:\/\//, 'http://');
        var patched = patchURL(asHttp);
        if (isWss) return patched.replace(/^https:\/\//, 'wss://').replace(/^http:\/\//, 'ws://');
        return patched.replace(/^https:\/\//, 'wss://').replace(/^http:\/\//, 'ws://');
    }
    window.WebSocket = function(url, protocols) {
        if (typeof url === 'string') url = patchWsURL(url);
        if (protocols !== undefined) return new OrigWebSocket(url, protocols);
        return new OrigWebSocket(url);
    };
    window.WebSocket.prototype = OrigWebSocket.prototype;
    window.WebSocket.CONNECTING = OrigWebSocket.CONNECTING;
    window.WebSocket.OPEN = OrigWebSocket.OPEN;
    window.WebSocket.CLOSING = OrigWebSocket.CLOSING;
    window.WebSocket.CLOSED = OrigWebSocket.CLOSED;

    // ── Block restricted paths via History API ──
    if (BLOCKED.length > 0) {
        function isBlocked(path) {
            var clean = path.split('?')[0].replace(/\/$/, '');
            for (var i = 0; i < BLOCKED.length; i++) {
                if (clean === BLOCKED[i] || clean.startsWith(BLOCKED[i]+'/')) return true;
            }
            return false;
        }
        var _push = history.pushState.bind(history);
        history.pushState = function(state, title, url) {
            if (typeof url === 'string') {
                try { var p = new URL(url, O); if (isBlocked(p.pathname)) { window.location.href = HOME; return; } } catch(e) {}
            }
            return _push(state, title, url);
        };
        var _replace = history.replaceState.bind(history);
        history.replaceState = function(state, title, url) {
            if (typeof url === 'string') {
                try { var p = new URL(url, O); if (isBlocked(p.pathname)) { window.location.href = HOME; return; } } catch(e) {}
            }
            return _replace(state, title, url);
        };
    }
})();
</script>`,
		targetHost, cdnHost, homePath, blockedListJS.String(), extraCDNJS.String(), triggerChecks.String(),
		func() string {
			if len(cfg.WatchdogTriggers) > 0 {
				return "true"
			}
			return "false"
		}(),
	)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ── LIMIT OVERLAY SCRIPT ──────────────────────────────────────────────────────

func limitOverlayScript() string {
	return `<script>
(function() {
    function showLimitPopup(msg) {
        if (document.getElementById('tm-limit-popup')) return;
        var overlay = document.createElement('div');
        overlay.id = 'tm-limit-popup';
        overlay.style.cssText = 'position:fixed;top:0;left:0;width:100vw;height:100vh;background:rgba(8,12,20,0.85);backdrop-filter:blur(12px);z-index:99999999;display:flex;align-items:center;justify-content:center;font-family:sans-serif;';
        var modal = document.createElement('div');
        modal.style.cssText = 'width:90%;max-width:480px;background:rgba(15,23,42,0.9);border:1px solid rgba(255,255,255,0.08);border-radius:24px;padding:32px;display:flex;flex-direction:column;align-items:center;text-align:center;gap:20px;';
        modal.innerHTML = '<div style="font-size:48px;background:rgba(239,68,68,0.1);width:80px;height:80px;border-radius:40px;display:flex;align-items:center;justify-content:center;border:1px solid rgba(239,68,68,0.2);">⚠️</div>' +
            '<h2 style="font-size:22px;font-weight:700;color:#f87171;margin:0;">Limit Reached</h2>' +
            '<p style="font-size:15px;color:#94a3b8;line-height:1.6;margin:0;">' + msg + '</p>' +
            '<button onclick="window.location.reload()" style="background:linear-gradient(135deg,#f59e0b,#d97706);color:#fff;border:none;padding:12px 24px;border-radius:12px;font-size:15px;font-weight:600;cursor:pointer;width:100%;">Refresh Page</button>';
        overlay.appendChild(modal);
        document.body.appendChild(overlay);
    }
    window.__toolsmandi_showLimitPopup = showLimitPopup;
})();
</script>`
}

// ── LIMIT COUNTER WIDGET SCRIPT ───────────────────────────────────────────────

func limitWidgetScript(cfg Config) string {
	creditLabel := cfg.CreditLabel
	if creditLabel == "" {
		creditLabel = "Credits"
	}
	return fmt.Sprintf(`<script>
(function() {
    var CREDIT_LABEL = '%s';
    var DISABLE_EXPORT = %v;
    var badge = document.createElement('div');
    badge.id = 'tm-limit-badge';
    badge.style.cssText = 'position:fixed;bottom:20px;right:20px;background:rgba(15,23,42,0.9);color:#e2e8f0;border:1px solid rgba(255,255,255,0.08);border-radius:14px;padding:10px 16px;font-family:sans-serif;font-size:13px;z-index:999999;backdrop-filter:blur(12px);box-shadow:0 8px 32px rgba(0,0,0,0.4);min-width:180px;';
    badge.innerHTML = '<div style="font-weight:700;font-size:11px;color:#64748b;letter-spacing:0.5px;margin-bottom:4px;">ToolsMandi</div><div id="tm-credit-text">Loading...</div>';
    function updateBadge() {
        fetch('/api/user-limits').then(function(r){ return r.json(); }).then(function(d) {
            if (!d.show_limit) { badge.style.display='none'; return; }
            var remaining = Math.max(0, d.credit_limit - d.credit_used);
            var color = remaining > 10 ? '#4ade80' : (remaining > 3 ? '#fb923c' : '#f87171');
            badge.querySelector('#tm-credit-text').innerHTML = '<span style="color:'+color+';font-weight:700;font-size:16px;">'+remaining+'</span> <span style="color:#64748b;">/ '+d.credit_limit+' '+CREDIT_LABEL+' left</span>';
        }).catch(function(){});
    }
    // Wait for body to be ready before appending (script is injected inside <head>)
    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', function() {
            document.body.appendChild(badge);
            updateBadge();
            setInterval(updateBadge, 30000);
        });
    } else {
        document.body.appendChild(badge);
        updateBadge();
        setInterval(updateBadge, 30000);
    }
})();
</script>`, creditLabel, cfg.DisableExportTracking)
}

// ── DECOMPRESSION HELPERS ─────────────────────────────────────────────────────

func decompressBody(resp *http.Response) ([]byte, error) {
	defer resp.Body.Close()
	var reader io.Reader = resp.Body
	switch resp.Header.Get("Content-Encoding") {
	case "gzip":
		gr, err := gzip.NewReader(resp.Body)
		if err != nil {
			return nil, err
		}
		defer gr.Close()
		reader = gr
	case "br":
		reader = brotli.NewReader(resp.Body)
	}
	return io.ReadAll(reader)
}

// ── WEBSOCKET PROXY ───────────────────────────────────────────────────────────

// bufferedConn wraps a net.Conn so already-buffered bytes (from bufio.Reader)
// are replayed before reading from the underlying connection.
type bufferedConn struct {
	net.Conn
	reader io.Reader
}

func (b *bufferedConn) Read(p []byte) (int, error) { return b.reader.Read(p) }

func proxyWebSocket(w http.ResponseWriter, r *http.Request, upstreamURL url.URL, cookieStr string, userAgent string, cfg Config, accountProxy string) {
	upstreamAddr := upstreamURL.Host
	useTLS := upstreamURL.Scheme == "https" || upstreamURL.Scheme == "wss"
	if !strings.Contains(upstreamAddr, ":") {
		if useTLS {
			upstreamAddr += ":443"
		} else {
			upstreamAddr += ":80"
		}
	}

	// Connect to upstream (TLS or plain)
	var upstreamConn net.Conn
	var err error
	if strings.TrimSpace(accountProxy) != "" {
		ctx, cancel := context.WithTimeout(context.WithValue(r.Context(), proxyContextKey, accountProxy), 20*time.Second)
		upstreamConn, err = dialChrome(ctx, upstreamAddr)
		cancel()
	} else if useTLS {
		upstreamConn, err = tls.Dial("tcp", upstreamAddr, &tls.Config{ServerName: upstreamURL.Hostname()})
	} else {
		upstreamConn, err = net.Dial("tcp", upstreamAddr)
	}
	if err != nil {
		log.Printf("[WS] Upstream dial failed for %s: %v", upstreamAddr, err)
		if strings.Contains(err.Error(), "proxy dial") {
			renderProxyProblem(w, r)
			return
		}
		http.Error(w, "WebSocket upstream unavailable", http.StatusBadGateway)
		return
	}
	defer upstreamConn.Close()

	// Build HTTP/1.1 upgrade request
	var reqBuf bytes.Buffer
	upstreamPath := upstreamURL.RequestURI()
	reqBuf.WriteString(fmt.Sprintf("GET %s HTTP/1.1\r\n", upstreamPath))
	reqBuf.WriteString(fmt.Sprintf("Host: %s\r\n", upstreamURL.Host))
	for k, vv := range r.Header {
		kl := strings.ToLower(k)
		if kl == "host" || kl == "cookie" {
			continue
		} // override below
		for _, v := range vv {
			reqBuf.WriteString(fmt.Sprintf("%s: %s\r\n", k, v))
		}
	}
	if cookieStr != "" {
		reqBuf.WriteString(fmt.Sprintf("Cookie: %s\r\n", cookieStr))
	}
	if userAgent != "" {
		reqBuf.WriteString(fmt.Sprintf("User-Agent: %s\r\n", userAgent))
	}
	reqBuf.WriteString(fmt.Sprintf("Origin: %s\r\n", cfg.TargetURL))
	reqBuf.WriteString("\r\n")

	if _, err = upstreamConn.Write(reqBuf.Bytes()); err != nil {
		log.Printf("[WS] Upstream write failed: %v", err)
		http.Error(w, "WebSocket upstream write failed", http.StatusBadGateway)
		return
	}

	// Read upstream 101 response
	upstreamBR := bufio.NewReader(upstreamConn)
	upstreamResp, err := http.ReadResponse(upstreamBR, nil)
	if err != nil {
		log.Printf("[WS] Upstream response read error: %v", err)
		http.Error(w, "WebSocket upstream response failed", http.StatusBadGateway)
		return
	}
	if upstreamResp.StatusCode != http.StatusSwitchingProtocols {
		log.Printf("[WS] Upstream did not upgrade: %s", upstreamResp.Status)
		http.Error(w, "WebSocket upstream rejected: "+upstreamResp.Status, http.StatusBadGateway)
		return
	}

	// Hijack client connection
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "WebSocket hijack unsupported", http.StatusInternalServerError)
		return
	}
	clientConn, clientBR, err := hj.Hijack()
	if err != nil {
		log.Printf("[WS] Hijack failed: %v", err)
		return
	}
	defer clientConn.Close()

	// Forward 101 Switching Protocols to client
	var respBuf bytes.Buffer
	respBuf.WriteString("HTTP/1.1 101 Switching Protocols\r\n")
	for k, vv := range upstreamResp.Header {
		for _, v := range vv {
			respBuf.WriteString(fmt.Sprintf("%s: %s\r\n", k, v))
		}
	}
	respBuf.WriteString("\r\n")
	if _, err = clientConn.Write(respBuf.Bytes()); err != nil {
		log.Printf("[WS] Client 101 write failed: %v", err)
		return
	}

	// Wrap connections to drain any already-buffered bytes
	var upConn io.ReadWriter = upstreamConn
	if upstreamBR.Buffered() > 0 {
		upConn = &bufferedConn{Conn: upstreamConn, reader: io.MultiReader(upstreamBR, upstreamConn)}
	}
	var clConn io.ReadWriter = clientConn
	if clientBR.Reader.Buffered() > 0 {
		clConn = &bufferedConn{Conn: clientConn, reader: io.MultiReader(clientBR.Reader, clientConn)}
	}

	log.Printf("[WS] ✅ WebSocket proxying: client ↔ %s%s", upstreamURL.Host, upstreamPath)
	done := make(chan struct{}, 2)
	go func() { io.Copy(upConn, clConn); done <- struct{}{} }()
	go func() { io.Copy(clConn, upConn); done <- struct{}{} }()
	<-done
	log.Printf("[WS] WebSocket closed for %s", upstreamURL.Host)
}

// ── MAIN PROXY HANDLER ────────────────────────────────────────────────────────

// isSSERequest returns true if the client expects a streaming SSE response.
func isSSEResponse(contentType string) bool {
	return strings.Contains(contentType, "text/event-stream")
}

func proxyHandler(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	path := r.URL.Path

	// Do NOT redirect /r/sas/* → /sas/* anymore. SellerAmp now 302s Yii
	// /sas/lookup → Next /r/sas/lookup; collapsing those paths caused search loops.

	// Banner "install extension" links to /extension — serve our host-bound installer.
	if path == "/extension" || path == "/extension/" {
		http.Redirect(w, r, "/ext-install", http.StatusFound)
		return
	}

	// ── 0. Skip proxy for admin API routes ──────────────────────────────────────
	if strings.HasPrefix(path, "/api/auth-handshake") ||
		strings.HasPrefix(path, "/api/device-bind") ||
		path == "/tm-device-sw.js" ||
		strings.HasPrefix(path, "/api/user-limits") ||
		strings.HasPrefix(path, "/api/rotate-session") ||
		strings.HasPrefix(path, "/access") ||
		path == "/ext-install" ||
		path == "/extension" ||
		path == "/extension/" ||
		path == "/extension.zip" ||
		path == "/__logs" ||
		path == "/__logs.json" ||
		path == "/__tm_enter" ||
		path == "/user/logout" {
		return // These are handled by their own handlers
	}

	// ── 1. Authenticate user (require ct_session cookie / ?__tm_s= / header) ─────
	isStatic := isStaticAssetPath(path)
	bootTok := strings.TrimSpace(r.URL.Query().Get("__tm_s"))
	currentUser, authErr := getAuthenticatedUser(r, cfg)
	if authErr != nil && bootTok != "" && usesPanelAccountMode(cfg) {
		// Search navigations often arrive with only ?__tm_s= after the cookie jar
		// dropped ct_session. Force restore + commit before denying.
		if sess, ok := loadPanelSessionToken(bootTok); ok && sess != nil {
			currentUser, authErr = panelSessionUsername(r)
			if authErr != nil {
				// Candidate order may have tried a dead jar cookie first in edge cases.
				currentUser = sess.username
				authErr = nil
			}
		}
	}
	if authErr == nil && (bootTok != "" || usesPanelAccountMode(cfg)) {
		tok := bootTok
		if tok == "" {
			if t, _, ok := resolveCtSession(r); ok {
				tok = t
			}
		}
		if tok != "" {
			commitPanelSessionCookie(w, r, cfg, tok)
			if bootTok != "" {
				log.Printf("[PANEL] bootstrap ok user=%s via __tm_s", currentUser)
			}
		}
	}
	if authErr != nil && !isStatic {
		// NextAuth poll should get JSON null, not Access Denied HTML (that page can
		// report cookie_share=missing and wipe the real tab session).
		if path == "/r/api/auth/session" {
			writeSellerAmpNextAuthSession(w, "")
			return
		}
		if path == "/r/api/auth/csrf" {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			fmt.Fprintf(w, `{"csrfToken":"tm-proxy-csrf"}`)
			return
		}
		cands := ctSessionCandidates(r)
		hasCt := len(cands) > 0
		tokPrefix := ""
		if len(cands) > 0 && len(cands[0]) >= 8 {
			tokPrefix = cands[0][:8]
		} else if len(cands) > 0 {
			tokPrefix = cands[0]
		}
		log.Printf("[AUTH] ❌ denied path=%s host=%s err=%v website_id=%d has_ct_session=%v ct_candidates=%d tok=%s…",
			path, r.Host, authErr, currentWebsiteID, hasCt, len(cands), tokPrefix)
		// Orphan / parent-domain ct_session blocks a fresh /access Set-Cookie.
		// Never clear from the extension iframe — that wiped the live tab session.
		if hasCt && !isChromeExtensionRequest(r) &&
			(strings.Contains(authErr.Error(), "session not found") || strings.Contains(authErr.Error(), "session ended") || strings.Contains(authErr.Error(), "missing session")) {
			clearStaleCtSessionCookies(w, r, cfg)
		}
		pushProxyLog(ProxyLogEntry{
			Source:  "AUTH",
			Level:   "error",
			Method:  r.Method,
			Path:    path,
			Status:  http.StatusUnauthorized,
			Detail:  authErr.Error(),
			HasUID:  r.Header.Get("X-UID") != "",
			HasAPI:  r.Header.Get("X-API-TOKEN") != "",
			CookieN: countCookieNames(r.Header.Get("Cookie")),
		})
		acceptHeader := r.Header.Get("Accept")
		isNavigation := strings.Contains(acceptHeader, "text/html")
		if isNavigation {
			renderAccessDeniedPage(w, cfg)
		} else {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			fmt.Fprintf(w, `{"error":"unauthorized","message":"Please log in via the member area."}`)
		}
		return
	}
	if isStatic && authErr != nil {
		// CSS/JS/images arrive without ?__tm_s=; cookie jar often dropped ct_session.
		currentUser = "guest_static"
	}

	// NextAuth session check — serve synthetic JSON (do not proxy / block).
	if path == "/r/api/auth/session" && (r.Method == http.MethodGet || r.Method == http.MethodHead || r.Method == http.MethodPost) {
		writeSellerAmpNextAuthSession(w, currentUser)
		return
	}
	if path == "/r/api/auth/csrf" && (r.Method == http.MethodGet || r.Method == http.MethodHead) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		fmt.Fprintf(w, `{"csrfToken":"tm-proxy-csrf"}`)
		return
	}
	if (path == "/r/api/auth/signout" || path == "/r/api/auth/session/sign-out") && (r.Method == http.MethodPost || r.Method == http.MethodGet) {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"url":"/"}`))
		return
	}

	// ── 2. Check blocked paths ────────────────────────────────────────────────────
	if isBlockedPath(path, cfg) {
		log.Printf("[BLOCK] User '%s' tried to access blocked path: %s", currentUser, path)
		pushProxyLog(ProxyLogEntry{
			Source:  "BLOCK",
			Level:   "warn",
			Method:  r.Method,
			Path:    path,
			Status:  http.StatusFound,
			User:    currentUser,
			Detail:  "blocked path",
			HasUID:  r.Header.Get("X-UID") != "",
			HasAPI:  r.Header.Get("X-API-TOKEN") != "",
			CookieN: countCookieNames(r.Header.Get("Cookie")),
		})
		if dbConnected {
			_, _ = db.Exec(
				"INSERT INTO ahrefs_violations_logs (website_id, username, client_ip, attempted_path) VALUES (?,?,?,?)",
				currentWebsiteID, currentUser, realClientIP(r), path,
			)
		}
		// /site/login ↔ /sas/lookup returnUrl loops if we 302 to home and home
		// (or a later search) sends the browser back through login again.
		if isSellerAmpAuthLocation(path) {
			tok, _, _ := resolveCtSession(r)
			renderSellerAmpAuthRecovery(w, r, cfg, tok, ToolAccount{}, currentUser)
			return
		}
		if cfg.HomePath != "" {
			http.Redirect(w, r, cfg.HomePath, http.StatusFound)
		} else {
			http.Redirect(w, r, "/", http.StatusFound)
		}
		return
	}

	// ── 3. Get active account for this session ────────────────────────────────────
	sessionToken := ""
	if tok, _, ok := resolveCtSession(r); ok {
		sessionToken = tok
	}
	var activeAcc ToolAccount
	if usesPanelAccountMode(cfg) {
		name, sessionErr := panelSessionUsername(r)
		if sessionErr != nil {
			if isStatic {
				var peekErr error
				activeAcc, peekErr = loadActivePanelAccount(cfg, panelRequestHost(r, cfg.PublicHost))
				if peekErr != nil {
					log.Printf("[PANEL] static asset account unavailable path=%s: %v", path, peekErr)
					http.Error(w, "Not Found", http.StatusNotFound)
					return
				}
			} else {
				renderAccessDeniedPage(w, cfg)
				return
			}
		} else if rejectPanelDevice(w, r, cfg) {
			return
		} else {
			currentUser = name
			var panelErr error
			activeAcc, panelErr = loadPanelSessionAccount(cfg, sessionToken)
			if panelErr != nil {
				log.Printf("[PANEL] mapped account unavailable: %v", panelErr)
				renderNoActiveAccountsPage(w, cfg)
				return
			}
		}
	} else if cfg.BypassAuth || !dbConnected {
		// Detect if connection is actually over HTTPS (behind reverse proxy)
		isHTTPS := r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https"
		// Auto-set session cookie if missing in local standalone mode
		if sessionToken == "" {
			sessionToken = "local_dev_session"
			http.SetCookie(w, &http.Cookie{
				Name:     "ct_session",
				Value:    sessionToken,
				Path:     "/",
				Expires:  time.Now().Add(24 * time.Hour),
				HttpOnly: true,
				Secure:   isHTTPS,              // Only set Secure flag when actually on HTTPS
				SameSite: http.SameSiteLaxMode, // Lax allows navigation across subdomains
			})
		}
		// Load dynamically from cookie.txt for hot-reloading
		data, err := os.ReadFile(cfg.CookieFile)
		if err != nil {
			log.Printf("[LOCAL] Failed to read local cookie file '%s': %v", cfg.CookieFile, err)
			renderNoActiveAccountsPage(w, cfg)
			return
		}
		// Parse cookie.txt — supports both raw 'name=val; ...' and JSON array format
		parsedCookie := parseCookieFromDB(string(data))
		activeAcc = ToolAccount{
			ID:        1,
			Name:      "Local Standalone Account",
			Cookie:    parsedCookie,
			UserAgent: cfg.UserAgent,
			Proxy:     "",
			ShowLimit: false,
		}
	} else {
		var found bool
		activeAcc, found = getSessionAssignedAccount(sessionToken)
		if !found {
			var assignErr error
			activeAcc, assignErr = autoAssignNextAccount(sessionToken)
			if assignErr != nil {
				renderNoActiveAccountsPage(w, cfg)
				return
			}
		}
	}

	// ── 4. Credit/Limit check — DISABLED (bypass_auth mode) ─────────────────────
	// Limits are not enforced in standalone/bypass mode.

	// ── 5. Build upstream request ─────────────────────────────────────────────────
	targetParsed, err := url.Parse(cfg.TargetURL)
	if err != nil {
		http.Error(w, "Bad gateway config", http.StatusBadGateway)
		return
	}

	upstreamURL := *r.URL
	upstreamURL.Scheme = targetParsed.Scheme
	upstreamURL.Host = targetParsed.Host
	upstreamURL.Path = sellerAmpUpstreamPath(path)
	// Never leak panel bootstrap token to SellerAmp.
	if q := upstreamURL.Query(); q.Has("__tm_s") {
		q.Del("__tm_s")
		upstreamURL.RawQuery = q.Encode()
	}

	// Handle CDN proxy routes
	cdnParsed, _ := url.Parse(cfg.CDNURL)
	if strings.HasPrefix(path, "/cdn-proxy/") && cdnParsed != nil {
		upstreamURL.Scheme = cdnParsed.Scheme
		upstreamURL.Host = cdnParsed.Host
		upstreamURL.Path = "/" + strings.TrimPrefix(path, "/cdn-proxy/")
	}

	// Handle Extra CDN routes
	isExtraCDN := false
	extraCDNIndex := -1
	for i, extra := range cfg.ExtraCDNDomains {
		prefix := fmt.Sprintf("/extra-cdn-%d/", i)
		if strings.HasPrefix(path, prefix) {
			extraClean := strings.TrimPrefix(strings.TrimPrefix(extra, "https://"), "http://")
			upstreamURL.Scheme = "https"
			if strings.HasPrefix(extra, "http://") {
				upstreamURL.Scheme = "http"
			}
			upstreamURL.Host = strings.Split(extraClean, "/")[0]
			upstreamURL.Path = "/" + strings.TrimPrefix(path, prefix)
			isExtraCDN = true
			extraCDNIndex = i
			break
		}
	}

	upstreamReq, err := http.NewRequestWithContext(
		context.WithValue(r.Context(), proxyContextKey, activeAcc.Proxy),
		r.Method, upstreamURL.String(), r.Body,
	)
	if err != nil {
		http.Error(w, "Failed to build upstream request", http.StatusInternalServerError)
		return
	}

	// Copy headers
	for k, vv := range r.Header {
		for _, v := range vv {
			upstreamReq.Header.Add(k, v)
		}
	}

	// SellerAmp /api/v2 needs X-UID + X-API-TOKEN. Browser sometimes omits them
	// (session hydrate race) → 401 Unauthorized toasts. Inject from cached HTML.
	ensureAPIAuthHeaders(upstreamReq)

	// Set account cookie and user-agent.
	// IMPORTANT: use ONLY the premium/account cookie for upstream.
	// Merging the browser Cookie header caused "400 Request Header Or Cookie Too Large"
	// on sas.selleramp.com nginx and broke CSRF/session → Unauthorized toasts.
	accountCookieStr := parseCookieFromDB(activeAcc.Cookie)
	upstreamReq.Header.Del("Cookie")
	hostWithoutPort := upstreamURL.Host
	if h, _, err := net.SplitHostPort(upstreamURL.Host); err == nil {
		hostWithoutPort = h
	}
	cookieSuffix := cfg.CookieDomainSuffix
	if cookieSuffix == "" {
		if tp, e := url.Parse(cfg.TargetURL); e == nil {
			h := tp.Host
			if hh, _, e2 := net.SplitHostPort(h); e2 == nil {
				h = hh
			}
			labels := strings.Split(h, ".")
			if len(labels) >= 2 {
				cookieSuffix = strings.Join(labels[len(labels)-2:], ".")
			} else {
				cookieSuffix = h
			}
		}
	}
	if accountCookieStr != "" && cookieSuffix != "" && strings.HasSuffix(hostWithoutPort, cookieSuffix) {
		upstreamReq.Header.Set("Cookie", accountCookieStr)
	}

	// ── WebSocket upgrade: hijack and bidirectionally pipe ───────────────────────
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		ua := activeAcc.UserAgent
		if ua == "" {
			ua = cfg.UserAgent
		}
		proxyWebSocket(w, r, upstreamURL, accountCookieStr, ua, cfg, activeAcc.Proxy)
		return
	}
	ua := activeAcc.UserAgent
	if ua == "" {
		ua = cfg.UserAgent
	}
	if ua != "" {
		upstreamReq.Header.Set("User-Agent", ua)
	}

	// Set upstream host header
	upstreamReq.Host = targetParsed.Host
	if strings.HasPrefix(path, "/cdn-proxy/") && cdnParsed != nil {
		upstreamReq.Host = cdnParsed.Host
	} else if isExtraCDN && extraCDNIndex >= 0 {
		extraClean := strings.TrimPrefix(strings.TrimPrefix(cfg.ExtraCDNDomains[extraCDNIndex], "https://"), "http://")
		upstreamReq.Host = strings.Split(extraClean, "/")[0]
	}

	// Strip hop-by-hop + forwarded headers. Leaking X-Forwarded-Host/Proto makes
	// SellerAmp emit Location back to our public host → self-path redirect loops.
	stripHopByHopAndForwarded(upstreamReq.Header)

	// Rewrite Origin and Referer — prefer config.json values (most reliable).
	// Falls back to request headers when config is blank (local dev mode).
	publicScheme := cfg.PublicScheme
	if publicScheme == "" {
		// Fallback: detect from reverse-proxy headers
		publicScheme = "http"
		if r.TLS != nil || r.Header.Get("X-Forwarded-Proto") == "https" || r.Header.Get("X-Forwarded-Ssl") == "on" {
			publicScheme = "https"
		}
	}
	publicHost := tenantPublicHost(r, cfg)
	if publicHost == "" {
		publicHost = r.Host
		if fwdHost := r.Header.Get("X-Forwarded-Host"); fwdHost != "" {
			publicHost = fwdHost
		}
	}
	publicBase := fmt.Sprintf("%s://%s", publicScheme, publicHost)
	targetBase := cfg.TargetURL

	origOrigin := r.Header.Get("Origin")
	origReferer := r.Header.Get("Referer")

	if origOrigin != "" {
		newOrigin := strings.ReplaceAll(origOrigin, publicBase, targetBase)
		u, err := url.Parse(newOrigin)
		if err == nil {
			newOrigin = u.Scheme + "://" + u.Host
		}
		upstreamReq.Header.Set("Origin", newOrigin)
	}

	if origReferer != "" {
		newReferer := strings.ReplaceAll(origReferer, publicBase, targetBase)
		for i := 0; i < 10; i++ {
			prefix := fmt.Sprintf("/extra-cdn-%d/", i)
			if strings.Contains(newReferer, prefix) {
				newReferer = strings.ReplaceAll(newReferer, prefix, "/")
			}
		}
		upstreamReq.Header.Set("Referer", newReferer)
	} else {
		upstreamReq.Header.Set("Referer", targetBase+"/")
	}

	upstreamResp, err := httpClient.Do(upstreamReq)
	if err != nil {
		log.Printf("[PROXY] Upstream request failed for user '%s' path '%s': %v", currentUser, path, err)
		if strings.Contains(err.Error(), "proxy dial") {
			renderProxyProblem(w, r)
			return
		}
		pushProxyLog(ProxyLogEntry{
			Source:  "PROXY",
			Level:   "error",
			Method:  r.Method,
			Path:    path,
			Status:  http.StatusBadGateway,
			User:    currentUser,
			Account: activeAcc.Name,
			Detail:  err.Error(),
			HasUID:  r.Header.Get("X-UID") != "",
			HasAPI:  r.Header.Get("X-API-TOKEN") != "",
			CookieN: countCookieNames(accountCookieStr),
		})
		if dbConnected {
			activeAcc, _ = switchToNextAccount(sessionToken, activeAcc.ID, activeAcc.Name, currentUser, "upstream_connection_error")
		}
		http.Error(w, "Bad Gateway", http.StatusBadGateway)
		return
	}

	// ── 7. Follow upstream redirects server-side; never bounce self-path to browser ─
	locationPairs := buildDomainReplacements(publicScheme, publicHost, cfg)
	cookieDirty := false
	currentUpstreamURL := upstreamURL
	seenFollow := map[string]bool{}

	for hop := 0; hop < 5; hop++ {
		if upstreamResp.StatusCode < 300 || upstreamResp.StatusCode >= 400 {
			break
		}
		rawLoc := strings.TrimSpace(upstreamResp.Header.Get("Location"))
		if rawLoc == "" {
			break
		}
		rewritten := rawLoc
		for _, pair := range locationPairs {
			rewritten = strings.ReplaceAll(rewritten, pair[0], pair[1])
		}
		setCookies := upstreamResp.Header.Values("Set-Cookie")
		pushProxyLog(ProxyLogEntry{
			Source:  "REDIRECT",
			Level:   "warn",
			Method:  r.Method,
			Path:    path,
			Status:  upstreamResp.StatusCode,
			User:    currentUser,
			Account: activeAcc.Name,
			Detail:  fmt.Sprintf("hop=%d setcookie=%d raw=%s loc=%s", hop, len(setCookies), clipLog(rawLoc, 100), clipLog(rewritten, 140)),
			HasUID:  r.Header.Get("X-UID") != "" || upstreamReq.Header.Get("X-UID") != "",
			HasAPI:  r.Header.Get("X-API-TOKEN") != "" || upstreamReq.Header.Get("X-API-TOKEN") != "",
			CookieN: countCookieNames(accountCookieStr),
		})
		if isSellerAmpAuthLocation(rawLoc) || isSellerAmpAuthLocation(rewritten) {
			log.Printf("[PROXY] auth redirect intercepted path=%s status=%d loc=%s", path, upstreamResp.StatusCode, clipLog(rawLoc, 160))
			_, _ = io.Copy(io.Discard, upstreamResp.Body)
			upstreamResp.Body.Close()
			renderSellerAmpAuthRecovery(w, r, cfg, sessionToken, activeAcc, currentUser)
			return
		}

		merged := mergeSetCookieHeader(accountCookieStr, setCookies)
		changed := merged != accountCookieStr
		if changed {
			accountCookieStr = merged
			cookieDirty = true
		}

		nextURL, resolveErr := resolveSellerAmpFollowURL(currentUpstreamURL, rawLoc, publicHost, targetParsed)
		if resolveErr != nil {
			log.Printf("[PROXY] redirect resolve failed path=%s loc=%s: %v", path, clipLog(rawLoc, 120), resolveErr)
			break
		}
		followKey := nextURL.Path + "?" + nextURL.RawQuery
		sameHop := followKey == currentUpstreamURL.Path+"?"+currentUpstreamURL.RawQuery
		// Same URL with no new cookies cannot progress. Revisit without cookie
		// change means +/%20 oscillation or a hard upstream loop.
		// Note: /sas/lookup → /r/sas/lookup is a real hop (different keys).
		if (sameHop && !changed) || (seenFollow[followKey] && !changed) {
			log.Printf("[PROXY] self-path redirect exhausted path=%s loc=%s setcookie=%d", path, clipLog(rawLoc, 160), len(setCookies))
			_, _ = io.Copy(io.Discard, upstreamResp.Body)
			upstreamResp.Body.Close()
			renderSellerAmpAuthRecovery(w, r, cfg, sessionToken, activeAcc, currentUser)
			return
		}
		seenFollow[followKey] = true

		_, _ = io.Copy(io.Discard, upstreamResp.Body)
		upstreamResp.Body.Close()

		followReq, reqErr := http.NewRequestWithContext(
			context.WithValue(r.Context(), proxyContextKey, activeAcc.Proxy),
			http.MethodGet, nextURL.String(), nil,
		)
		if reqErr != nil {
			http.Error(w, "Failed to follow upstream redirect", http.StatusBadGateway)
			return
		}
		if ua := strings.TrimSpace(activeAcc.UserAgent); ua != "" {
			followReq.Header.Set("User-Agent", ua)
		} else if cfg.UserAgent != "" {
			followReq.Header.Set("User-Agent", cfg.UserAgent)
		}
		followReq.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
		followReq.Header.Set("Referer", targetBase+"/")
		followReq.Host = targetParsed.Host
		stripHopByHopAndForwarded(followReq.Header)
		ensureAPIAuthHeaders(followReq)
		if accountCookieStr != "" {
			followReq.Header.Set("Cookie", accountCookieStr)
		}
		log.Printf("[PROXY] following upstream redirect hop=%d → %s cookies=%d setcookie=%d", hop+1, clipLog(nextURL.String(), 160), countCookieNames(accountCookieStr), len(setCookies))
		upstreamResp, err = httpClient.Do(followReq)
		if err != nil {
			log.Printf("[PROXY] follow failed path=%s: %v", path, err)
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}
		currentUpstreamURL = *nextURL
		upstreamReq = followReq
	}
	defer upstreamResp.Body.Close()

	// A bare "403 Forbidden" page from upstream, on an account that goes out through a
	// proxy, is almost always that proxy being refused — the tool itself is fine. The
	// customer used to get that blank page with nothing to act on.
	if (upstreamResp.StatusCode == http.StatusForbidden || upstreamResp.StatusCode == http.StatusProxyAuthRequired) &&
		strings.TrimSpace(activeAcc.Proxy) != "" &&
		(isDocumentNavigation(r) || strings.Contains(r.Header.Get("Accept"), "text/html")) {
		log.Printf("[PROXY] upstream %d through the account proxy, showing the proxy card (path %s)", upstreamResp.StatusCode, path)
		renderProxyProblem(w, r)
		return
	}
	if cookieDirty {
		persistPanelAccountCookieHeader(cfg, activeAcc.ID, accountCookieStr)
	}

	contentType := upstreamResp.Header.Get("Content-Type")
	logUpstream := func(body []byte) {
		if !shouldLogUpstreamStatus(upstreamResp.StatusCode, path) {
			return
		}
		pushProxyLog(ProxyLogEntry{
			Source:  "UPSTREAM",
			Level:   "error",
			Method:  r.Method,
			Path:    path,
			Status:  upstreamResp.StatusCode,
			User:    currentUser,
			Account: activeAcc.Name,
			Detail:  snippetForLog(body, upstreamResp.Header.Get("Content-Type")),
			HasUID:  r.Header.Get("X-UID") != "" || upstreamReq.Header.Get("X-UID") != "",
			HasAPI:  r.Header.Get("X-API-TOKEN") != "" || upstreamReq.Header.Get("X-API-TOKEN") != "",
			CookieN: countCookieNames(accountCookieStr),
		})
	}

	if upstreamResp.StatusCode >= 300 && upstreamResp.StatusCode < 400 {
		if rawLoc := strings.TrimSpace(upstreamResp.Header.Get("Location")); rawLoc != "" {
			rewritten := rawLoc
			for _, pair := range locationPairs {
				rewritten = strings.ReplaceAll(rewritten, pair[0], pair[1])
			}
			if isSellerAmpAuthLocation(rawLoc) || isSellerAmpAuthLocation(rewritten) ||
				sellerAmpSelfPathRedirect(r, rewritten, publicHost) || sellerAmpSameResourceRedirect(r, rewritten, publicHost) {
				log.Printf("[PROXY] redirect exhausted path=%s status=%d loc=%s", path, upstreamResp.StatusCode, clipLog(rawLoc, 160))
				_, _ = io.Copy(io.Discard, upstreamResp.Body)
				renderSellerAmpAuthRecovery(w, r, cfg, sessionToken, activeAcc, currentUser)
				return
			}
			_ = breakSellerAmpAuthLocation(rewritten, publicScheme, publicHost, cfg)
		}
	}

	for k, vv := range upstreamResp.Header {
		kLower := strings.ToLower(k)
		if kLower == "set-cookie" {
			continue
		} // Never forward upstream Set-Cookie to browser
		if kLower == "content-encoding" {
			continue
		} // We'll re-encode
		if kLower == "content-length" {
			continue
		} // Will be recalculated
		if kLower == "transfer-encoding" {
			continue
		}
		if kLower == "strict-transport-security" {
			continue
		} // Strip HSTS to prevent HTTPS upgrades
		if kLower == "location" {
			for _, v := range vv {
				newLoc := v
				for _, pair := range locationPairs {
					newLoc = strings.ReplaceAll(newLoc, pair[0], pair[1])
				}
				newLoc = breakSellerAmpAuthLocation(newLoc, publicScheme, publicHost, cfg)
				w.Header().Add(k, newLoc)
			}
			continue
		}
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}

	// Force disable browser cache for all dynamic/static/API responses
	w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
	w.Header().Set("Pragma", "no-cache")
	w.Header().Set("Expires", "0")

	// ── 8. SSE (Server-Sent Events) passthrough ───────────────────────────────────
	if isSSEResponse(contentType) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		w.Header().Set("X-Accel-Buffering", "no")
		w.WriteHeader(upstreamResp.StatusCode)
		flusher, canFlush := w.(http.Flusher)
		buf := make([]byte, 4096)
		for {
			n, err := upstreamResp.Body.Read(buf)
			if n > 0 {
				if _, werr := w.Write(buf[:n]); werr != nil {
					break
				}
				if canFlush {
					flusher.Flush()
				}
			}
			if err != nil {
				break
			}
		}
		return
	}

	// ── 9. Process HTML responses (inject scripts, rewrite URLs) ──────────────────
	isHTML := strings.Contains(contentType, "text/html")
	if isHTML {
		bodyBytes, err := decompressBody(upstreamResp)
		if err != nil {
			w.WriteHeader(upstreamResp.StatusCode)
			return
		}
		logUpstream(bodyBytes)

		// Cache api token/uid from page payload for later /api/v2 calls
		captureAPICredentials(bodyBytes)

		// Rewrite domain references
		pairs := buildDomainReplacements(publicScheme, publicHost, cfg)
		bodyBytes = rewriteBody(bodyBytes, pairs)

		// Strip upstream CSP/XFO then re-allow extension framing.
		w.Header().Del("Content-Security-Policy")
		w.Header().Del("Content-Security-Policy-Report-Only")
		allowExtensionFraming(w)
		// Skip full devicePageScript (visibility:hidden + deny races). Inject a light
		// session keepalive instead: cookie jar often keeps a dead ct_session, so every
		// same-origin navigation/fetch must carry ?__tm_s= / X-Ct-Session from sessionStorage.

		// Inject our patcher script before </head> (no limit widgets)
		injectStr := sessionKeepaliveScript() + patcherScript(cfg)
		if strings.TrimSpace(cfg.InjectCSS) != "" {
			injectStr += "<style>" + cfg.InjectCSS + "</style>"
			// Keep header nav hidden even after Next.js client navigations/re-renders
			injectStr += `<script>(function(){function hideSasNav(){document.querySelectorAll('a[href*="/r/sas/advanced-search"],a[href*="/sas/history"]').forEach(function(a){var ul=a.closest("ul");if(ul)ul.style.setProperty("display","none","important");});}hideSasNav();new MutationObserver(hideSasNav).observe(document.documentElement,{childList:true,subtree:true});})();</script>`
		}
		bodyBytes = regexp.MustCompile(`(?i)</head>`).ReplaceAll(bodyBytes, []byte(injectStr+"</head>"))

		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(upstreamResp.StatusCode)
		w.Write(bodyBytes)
		return
	}

	// ── 10. For JSON/JS/CSS/binary: rewrite and stream ────────────────────────────
	isRewritable := strings.Contains(contentType, "javascript") || strings.Contains(contentType, "application/json") || strings.Contains(contentType, "text/css")
	if isRewritable {
		bodyBytes, err := decompressBody(upstreamResp)
		if err == nil {
			logUpstream(bodyBytes)
			pairs := buildDomainReplacements(publicScheme, publicHost, cfg)
			bodyBytes = rewriteBody(bodyBytes, pairs)
			w.WriteHeader(upstreamResp.StatusCode)
			w.Write(bodyBytes)
			return
		}
	}

	// ── 11. Pass through everything else ─────────────────────────────────────────
	if shouldLogUpstreamStatus(upstreamResp.StatusCode, path) {
		bodyBytes, err := decompressBody(upstreamResp)
		if err == nil {
			logUpstream(bodyBytes)
			w.WriteHeader(upstreamResp.StatusCode)
			w.Write(bodyBytes)
			return
		}
	}
	w.WriteHeader(upstreamResp.StatusCode)
	io.Copy(w, upstreamResp.Body)
}

// ── CORS MIDDLEWARE ───────────────────────────────────────────────────────────

func withCORS(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Cookie, Authorization")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		h(w, r)
	}
}

// ── MAIN ──────────────────────────────────────────────────────────────────────

func main() {
	log.SetFlags(log.LstdFlags | log.Lshortfile)
	cfg := loadConfig()
	log.Printf("🚀 Starting Generic Tool Proxy — Tool: %s | Target: %s | Port: %s", cfg.ToolName, cfg.TargetURL, cfg.Port)
	initDB(cfg)
	resolveWebsiteID(cfg.PublicHost)
	startDailyResetCron()

	mux := http.NewServeMux()

	// ── API routes ────────────────────────────────────────────────────────────────
	mux.HandleFunc("/api/auth-handshake", withCORS(authHandshakeHandler))
	mux.HandleFunc("/api/user-limits", withCORS(userLimitsAPIHandler))
	mux.HandleFunc("/api/rotate-session", withCORS(rotateSessionHandler))

	// ── Access handler (OTT → session cookie) ────────────────────────────────────
	mux.HandleFunc("/api/device-bind", deviceBindHandler)
	mux.HandleFunc("/__tm_access_denied", serveAccessDeniedHTML)
	mux.HandleFunc("/__tm_enter", sessionEnterHandler)
	mux.HandleFunc("/tm-device-sw.js", serveDeviceSW)
	mux.HandleFunc("/access", accessHandler)

	// ── Extension install (multi-tenant ZIP bound to this host) ───────────────────
	mux.HandleFunc("/ext-install", extensionInstallPageHandler)
	mux.HandleFunc("/extension.zip", extensionZipHandler)
	mux.HandleFunc("/__logs", liveLogsPageHandler)
	mux.HandleFunc("/__logs.json", liveLogsJSONHandler)

	// ── Logout ────────────────────────────────────────────────────────────────────
	mux.HandleFunc("/user/logout", func(w http.ResponseWriter, r *http.Request) {
		if dbConnected {
			if c, err := r.Cookie("ct_session"); err == nil {
				_, _ = db.Exec("DELETE FROM ahrefs_sessions WHERE session_token = ? AND website_id = ?", c.Value, currentWebsiteID)
			}
		}
		http.SetCookie(w, &http.Cookie{
			Name:     "ct_session",
			Value:    "",
			Path:     "/",
			Expires:  time.Unix(0, 0),
			MaxAge:   -1,
			HttpOnly: true,
			Secure:   true,
			SameSite: http.SameSiteStrictMode,
		})
		cfg := loadConfig()
		memberAreaURL := cfg.MemberAreaURL
		if memberAreaURL == "" {
			memberAreaURL = "/"
		}
		http.Redirect(w, r, memberAreaURL, http.StatusFound)
	})

	// ── Proxy catch-all ───────────────────────────────────────────────────────────
	mux.HandleFunc("/", proxyHandler)

	// ── Security middleware wrapper ───────────────────────────────────────────────
	secureHandler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := loadConfig()
		// Force HTTPS redirect (when running behind reverse proxy with X-Forwarded-Proto)
		if r.Header.Get("X-Forwarded-Proto") == "http" && strings.EqualFold(cfg.PublicScheme, "https") {
			target := "https://" + r.Host + r.URL.RequestURI()
			http.Redirect(w, r, target, http.StatusMovedPermanently)
			return
		}
		// Security headers — never SAMEORIGIN; extension iframe needs to embed this host.
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-XSS-Protection", "1; mode=block")
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")
		allowExtensionFraming(w)
		mux.ServeHTTP(w, r)
	})

	addr := ":" + cfg.Port
	log.Printf("✅ Generic Tool Proxy listening on %s", addr)
	server := &http.Server{
		Addr:         addr,
		Handler:      secureHandler,
		ReadTimeout:  120 * time.Second,
		WriteTimeout: 120 * time.Second,
		IdleTimeout:  180 * time.Second,
	}
	if err := server.ListenAndServe(); err != nil {
		log.Fatalf("[SERVER] Fatal: %v", err)
	}
}
