package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"panel-api/automation"
	"panel-api/automation/ahrefs"
	"panel-api/automation/amz"
	"panel-api/automation/azad"
	"panel-api/automation/chatgpt"
	"panel-api/automation/erank"
	"panel-api/automation/fivestar"
	"panel-api/automation/markhor"
	"panel-api/automation/noxtools"
	"panel-api/automation/rankytools"
	"panel-api/automation/sellthetrend"
	"panel-api/automation/seoshope"
	"panel-api/automation/toolbaazar"
	"panel-api/automation/zik"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

const automationJobTimeout = 180 * time.Second

// cookieJSON stays as the name this file already uses. The type lives in the
// shared automation package so each portal folder can use it.
type cookieJSON = automation.Cookie

var (
	errAutomationLoginPage = automation.ErrLoginPage
	errAutomationRejected  = automation.ErrRejected
	errAutomationNoCookie  = automation.ErrNoCookie
	errAutomationDecrypt   = automation.ErrDecrypt
	errAutomationCSRF      = automation.ErrCSRF
	errAutomationTimeout   = automation.ErrTimeout
	errAutomationDenied    = automation.ErrDenied
	errAutomationUpstream  = automation.ErrUpstream
	errAutomationHomepage  = errors.New("enable the homepage job first")
)

func cookiesToJSON(cookies []cookieJSON) (string, error) { return automation.CookiesToJSON(cookies) }
func parseStoredCookies(raw string) []cookieJSON         { return automation.ParseStoredCookies(raw) }
func cookieValues(cookies []cookieJSON) []string         { return automation.CookieValues(cookies) }

var (
	recipeMu          sync.Mutex
	automationRecipes = map[string]automation.Recipe{
		"markhor":            markhor.Recipe{},
		"azad":               azad.Recipe{},
		"toolbaazar":         toolbaazar.Recipe{},
		"amztoolsconsultant": amz.Recipe{},
		// Semrush recloud pool (sr02) — separate login from Keepa/Home/Shared tools.
		"amz_sr02":      amz.Recipe{},
		"ahrefs":        ahrefs.Recipe{},
		"chatgpt":       chatgpt.Recipe{},
		"zikaanalytics": zik.Recipe{},
		"erank":         erank.Recipe{},
		"sellthetrend":  sellthetrend.Recipe{},
		"noxtools":      noxtools.Recipe{},
		"rankytools":    rankytools.Recipe{},
		"5starseotools": fivestar.Recipe{},
		"seoshope":      seoshope.Recipe{},
	}
	automationProviderNames = map[string]string{
		"markhor": "Markhor", "azad": "Azad", "toolbaazar": "Toolbaazar",
		"amztoolsconsultant": "Amz Tools Consultant",
		"amz_sr02":           "Amz Semrush Pool",
		"ahrefs":             "Ahrefs",
		"chatgpt":            "ChatGPT",
		"zikaanalytics":      "ZikAnalytics",
		"erank":              "eRank",
		"sellthetrend":       "Sell The Trend",
		"noxtools":           "NoxTools",
		"rankytools":         "RankyTools",
		"5starseotools":      "5StarSeoTools",
		"seoshope":           "Seoshope",
	}
	automationCredLocks sync.Map
	automationKeyWarn   sync.Once
	automationMySQLIDs  sync.Once
)

func recipeFor(id string) (automation.Recipe, bool) {
	recipeMu.Lock()
	defer recipeMu.Unlock()
	recipe, ok := automationRecipes[strings.TrimSpace(id)]
	return recipe, ok
}

func knownAutomationProvider(id string) bool {
	_, ok := recipeFor(id)
	return ok
}

func automationCredLock(id int) *sync.Mutex {
	value, _ := automationCredLocks.LoadOrStore(id, &sync.Mutex{})
	return value.(*sync.Mutex)
}

func automationKey() []byte {
	raw := strings.TrimSpace(os.Getenv("GT4RENTS_AUTOMATION_KEY"))
	if raw == "" {
		if strings.TrimSpace(os.Getenv("GT4RENTS_MYSQL_PASSWORD")) != "" {
			automationKeyWarn.Do(func() {
				log.Printf("[automation] GT4RENTS_AUTOMATION_KEY is empty; using the built-in key")
			})
		}
		raw = "panel-automation-sqlite-test-key"
	} else {
		automationKeyWarn.Do(func() {
			log.Printf("[automation] GT4RENTS_AUTOMATION_KEY is set")
		})
	}
	sum := sha256.Sum256([]byte(raw))
	return sum[:]
}

func encryptAutomation(plain string) (string, error) {
	block, err := aes.NewCipher(automationKey())
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(gcm.Seal(nonce, nonce, []byte(plain), nil)), nil
}

func decryptAutomation(enc string) (string, error) {
	plain, err := openAutomationSecret(enc, automationKey())
	if err == nil {
		return plain, nil
	}
	if strings.TrimSpace(os.Getenv("GT4RENTS_AUTOMATION_KEY")) == "" {
		return "", err
	}
	sum := sha256.Sum256([]byte("panel-automation-sqlite-test-key"))
	plain, fallbackErr := openAutomationSecret(enc, sum[:])
	if fallbackErr != nil {
		return "", err
	}
	log.Printf("[automation] credential opened with the previous key")
	return plain, nil
}

func openAutomationSecret(enc string, key []byte) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(strings.TrimSpace(enc))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(raw) < gcm.NonceSize() {
		return "", errors.New("short secret")
	}
	plain, err := gcm.Open(nil, raw[:gcm.NonceSize()], raw[gcm.NonceSize():], nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *server) ensureAutomationTables() {
	if s != nil {
		ensureAutomationTables(s.db)
	}
}

func ensureAutomationTables(db *sql.DB) {
	if db == nil {
		return
	}
	statements := []string{
		`CREATE TABLE IF NOT EXISTS automation_credentials (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			provider TEXT NOT NULL,
			username TEXT NOT NULL,
			password_enc TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS automation_storage (
			credential_id INTEGER PRIMARY KEY,
			cookies_json TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			user_agent TEXT NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS automation_jobs (
			id INTEGER PRIMARY KEY,
			name TEXT NOT NULL,
			provider TEXT NOT NULL,
			credential_id INTEGER NOT NULL,
			target_website_id INTEGER NOT NULL,
			target_account_id INTEGER NOT NULL DEFAULT 0,
			interval_minutes INTEGER NOT NULL,
			enabled INTEGER NOT NULL DEFAULT 0,
			run_requested INTEGER NOT NULL DEFAULT 0,
			next_run_at TEXT NOT NULL,
			last_run_at TEXT NOT NULL DEFAULT '',
			last_result TEXT NOT NULL DEFAULT '',
			last_reason TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE TABLE IF NOT EXISTS automation_logs (
			id INTEGER PRIMARY KEY,
			job_id INTEGER NOT NULL,
			job_name TEXT NOT NULL,
			credential_id INTEGER NOT NULL,
			credential_name TEXT NOT NULL,
			level TEXT NOT NULL,
			message TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX IF NOT EXISTS idx_automation_logs_created ON automation_logs(created_at)`,
		`CREATE INDEX IF NOT EXISTS idx_automation_jobs_due ON automation_jobs(enabled, next_run_at)`,
		`CREATE TABLE IF NOT EXISTS automation_job_sites (
			job_id INTEGER NOT NULL,
			website_id INTEGER NOT NULL,
			PRIMARY KEY (job_id, website_id)
		)`,
		`CREATE TABLE IF NOT EXISTS account_session_ok (
			account_id INTEGER NOT NULL PRIMARY KEY,
			ok_at VARCHAR(40) NOT NULL DEFAULT ''
		)`,
		`CREATE TABLE IF NOT EXISTS automation_signals (
			id INTEGER PRIMARY KEY,
			website_id INTEGER NOT NULL,
			created_at TEXT NOT NULL,
			state TEXT NOT NULL
		)`,
	}
	for _, statement := range statements {
		_, _ = db.Exec(statement)
	}
	for _, statement := range []string{
		`ALTER TABLE automation_jobs ADD COLUMN last_trigger_at VARCHAR(40) NOT NULL DEFAULT ''`,
		`ALTER TABLE automation_jobs ADD COLUMN queued_cause VARCHAR(16) NOT NULL DEFAULT ''`,
		`ALTER TABLE automation_jobs ADD COLUMN running INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE automation_jobs ADD COLUMN run_cause VARCHAR(16) NOT NULL DEFAULT ''`,
		`ALTER TABLE automation_jobs ADD COLUMN wake_website_id INTEGER NOT NULL DEFAULT 0`,
		`ALTER TABLE automation_jobs ADD COLUMN job_kind VARCHAR(16) NOT NULL DEFAULT 'tool'`,
		`ALTER TABLE automation_credentials ADD COLUMN totp_enc TEXT`,
		`ALTER TABLE automation_storage ADD COLUMN user_agent VARCHAR(2048) NOT NULL DEFAULT ''`,
	} {
		if _, err := db.Exec(statement); err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "duplicate column") || strings.Contains(msg, "already exists") {
				continue
			}
			log.Printf("[automation] column update failed: %v", err)
		}
	}
	// MySQL: widen cause columns (seed/failover strings were truncated / ERROR 1406 on VARCHAR(16)).
	// SQLite ignores MODIFY — short causes ('seed','failover','manual','missing') still fit 16.
	for _, statement := range []string{
		`ALTER TABLE automation_jobs MODIFY COLUMN queued_cause VARCHAR(64) NOT NULL DEFAULT ''`,
		`ALTER TABLE automation_jobs MODIFY COLUMN run_cause VARCHAR(64) NOT NULL DEFAULT ''`,
	} {
		if _, err := db.Exec(statement); err != nil {
			msg := strings.ToLower(err.Error())
			if strings.Contains(msg, "syntax") || strings.Contains(msg, "modify") {
				continue
			}
			log.Printf("[automation] column widen skipped: %v", err)
		}
	}
	ensureAmzToolsConsultantJobs(db)
	ensureAmzRecloudPoolJob(db)
	if automationRetireEnabled() {
		ensureNoxtoolsJobs(db)
	}
	ensureNoxRecloudPoolJob(db)
	ensureNoxSiteAuditRecloudPoolJob(db)
	ensureAzadRecloudPoolLinks(db)
	removeMarkhorFromRecloudPool(db)
	ensureSeoshopeRecloudPoolJob(db)
	ensureSeoshopeSiteAuditRecloudPoolJob(db) // after Seoshope credential/home seed
	if automationRetireEnabled() {
		retireUnusedAutomationJobs(db)
	}
	ensureChatGPTAmzPremiumJob(db)
	if strings.TrimSpace(os.Getenv("GT4RENTS_MYSQL_PASSWORD")) == "" {
		return
	}
	automationMySQLIDs.Do(func() {
		for _, table := range []string{"automation_credentials", "automation_jobs", "automation_logs", "automation_signals"} {
			_, _ = db.Exec(`ALTER TABLE ` + table + ` MODIFY COLUMN id INTEGER NOT NULL AUTO_INCREMENT`)
		}
	})
}

// ensureAmzToolsConsultantJobs restores the original ATC automation only:
//
//	Home (session) + Shared (Helium Diamond + cookie followers) + Keepa (browseanywhere).
//
// Semrush pool (sr02) lives on provider amz_sr02 — never mixed here.
func ensureAmzToolsConsultantJobs(db *sql.DB) {
	if db == nil {
		return
	}
	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='amztoolsconsultant' ORDER BY id LIMIT 1`).Scan(&credID) != nil || credID <= 0 {
		return
	}
	interval := 22
	var homeInterval int
	if db.QueryRow(`SELECT interval_minutes FROM automation_jobs WHERE credential_id=? AND job_kind='session' ORDER BY id LIMIT 1`, credID).Scan(&homeInterval) == nil && homeInterval >= 5 {
		interval = homeInterval
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var sessionID int
	if db.QueryRow(`SELECT id FROM automation_jobs WHERE credential_id=? AND job_kind='session' ORDER BY id LIMIT 1`, credID).Scan(&sessionID) != nil || sessionID <= 0 {
		next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
		if _, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,0,0,?,1,0,?,'','','',?,?, 'session')`,
			"AmzToolsConsultant Home", "amztoolsconsultant", credID, interval, next, now, now); err != nil {
			log.Printf("[automation] amztoolsconsultant home job: %v", err)
		} else {
			log.Printf("[automation] added AmzToolsConsultant Home session job")
		}
	} else {
		_, _ = db.Exec(`UPDATE automation_jobs SET name=?, provider='amztoolsconsultant' WHERE id=?`, "AmzToolsConsultant Home", sessionID)
	}

	sharedPrefixes := []string{
		"amzcheliumdia", "amzcheliumplat", "amzcselleramp", "amzccg", "amzcft", "amzcnichs", "amzcenv",
	}
	websiteIDByPrefix := map[string]int{}
	accountIDByPrefix := map[string]int{}
	for _, prefix := range append(append([]string{}, sharedPrefixes...), "amzckeepa") {
		var websiteID int
		err := db.QueryRow(`SELECT id FROM websites
			WHERE kind='recloud' AND lower(domain) LIKE lower(?)
			ORDER BY CASE WHEN domain LIKE '%.upays.in' THEN 0 ELSE 1 END, id LIMIT 1`,
			prefix+".%").Scan(&websiteID)
		if err != nil || websiteID <= 0 {
			continue
		}
		websiteIDByPrefix[prefix] = websiteID
		var accountID int
		_ = db.QueryRow(`SELECT id FROM accounts WHERE website_id=? ORDER BY id LIMIT 1`, websiteID).Scan(&accountID)
		if accountID > 0 {
			accountIDByPrefix[prefix] = accountID
		}
	}
	diamondWebsiteID := websiteIDByPrefix["amzcheliumdia"]
	diamondAccountID := accountIDByPrefix["amzcheliumdia"]
	keepaWebsiteID := websiteIDByPrefix["amzckeepa"]

	keepWebsite := map[int]bool{}
	if diamondWebsiteID > 0 {
		keepWebsite[diamondWebsiteID] = true
	}
	if keepaWebsiteID > 0 {
		keepWebsite[keepaWebsiteID] = true
	}
	rows, err := db.Query(`SELECT id, target_website_id, name FROM automation_jobs
		WHERE credential_id=? AND COALESCE(job_kind,'tool')='tool'`, credID)
	if err == nil {
		type dropJob struct {
			id, website int
			name        string
		}
		var drop []dropJob
		for rows.Next() {
			var item dropJob
			if rows.Scan(&item.id, &item.website, &item.name) != nil {
				continue
			}
			if keepWebsite[item.website] {
				continue
			}
			drop = append(drop, item)
		}
		rows.Close()
		for _, item := range drop {
			// Recloud-pool Semrush jobs (sr02 etc.) are managed by ensureAmzRecloudPoolJob — never drop them here.
			// Query after rows.Close — nested QueryRow while rows are open deadlocks SQLite.
			var kind string
			_ = db.QueryRow(`SELECT COALESCE(kind,'') FROM websites WHERE id=?`, item.website).Scan(&kind)
			if kind == "recloud_pool" {
				continue
			}
			_, _ = db.Exec(`DELETE FROM automation_job_sites WHERE job_id=?`, item.id)
			if _, err := db.Exec(`DELETE FROM automation_jobs WHERE id=?`, item.id); err != nil {
				log.Printf("[automation] remove extra amz job %s: %v", item.name, err)
			} else {
				log.Printf("[automation] removed extra AmzToolsConsultant job %q (website %d)", item.name, item.website)
			}
		}
	}

	ensureOne := func(name string, websiteID int) {
		if websiteID <= 0 {
			return
		}
		var jobID int
		err := db.QueryRow(`SELECT id FROM automation_jobs WHERE credential_id=? AND target_website_id=? AND COALESCE(job_kind,'tool')='tool' ORDER BY id LIMIT 1`,
			credID, websiteID).Scan(&jobID)
		if err == nil && jobID > 0 {
			// Never force enabled=1 — operator disable must stick across ensure/list calls.
			_, _ = db.Exec(`UPDATE automation_jobs SET name=?, provider='amztoolsconsultant' WHERE id=?`, name, jobID)
			return
		}
		next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
		if _, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,0,?,1,0,?,'','','',?,?, 'tool')`,
			name, "amztoolsconsultant", credID, websiteID, interval, next, now, now); err != nil {
			log.Printf("[automation] amz job %s: %v", name, err)
			return
		}
		log.Printf("[automation] added job %s → website %d", name, websiteID)
	}
	ensureOne("AmzToolsConsultant Shared", diamondWebsiteID)
	ensureOne("AmzToolsConsultant Keepa", keepaWebsiteID)

	if diamondAccountID <= 0 {
		return
	}
	for _, prefix := range sharedPrefixes {
		if prefix == "amzcheliumdia" {
			continue
		}
		accountID := accountIDByPrefix[prefix]
		if accountID <= 0 || accountID == diamondAccountID {
			continue
		}
		_, _ = db.Exec(`DELETE FROM account_cookie_links WHERE follower_account_id=?`, accountID)
		if _, err := db.Exec(`INSERT INTO account_cookie_links (follower_account_id, source_account_id, created_at) VALUES (?,?,?)`,
			accountID, diamondAccountID, now); err != nil {
			log.Printf("[automation] amz cookie share %s: %v", prefix, err)
			continue
		}
		log.Printf("[automation] shared AmzToolsConsultant cookie: %s account %d ← Shared source %d", prefix, accountID, diamondAccountID)
	}
}

// ensureNoxtoolsJobs retires the old one-click NoxTools jobs.
// Nox Semrush Pool stays, because the Semrush recloud pool still uses it.
func ensureNoxtoolsJobs(db *sql.DB) {
	if db == nil {
		return
	}
	retireAutomationJobsByName(db, []string{
		"noxtools home", "noxtools semrush 1", "noxtools semrush 2", "noxtools semrush 3",
		"noxtools semrush 4", "noxtools semrush 5",
		"noxtools site audit 1", "noxtools site audit 2", "noxtools site audit 3",
	})
}

var retiredAutomationJobNames = []string{
	"5starseotools home",
	"azad grammarly",
	"azad jasper",
	"azad kwfinder",
	"azad leonardo",
	"azad quillbot",
	"azad rewritify",
	"azad semrush 2",
	"azad semrush 5",
	"azad semrush audit 1",
	"markhor home",
	"markhor semrush 1",
	"markhor semrush pool",
	"noxtools home",
	"noxtools semrush 1",
	"noxtools semrush 2",
	"noxtools semrush 3",
	"noxtools semrush 4",
	"noxtools semrush 5",
	"noxtools site audit 1",
	"noxtools site audit 2",
	"noxtools site audit 3",
	"rankytools home",
	"rankytools semrush",
	"toolbaazar home",
	"toolbaazar semrush",
	"toolbaazar site audit",
}

func retireAutomationJobsByName(db *sql.DB, names []string) {
	if db == nil {
		return
	}
	for _, name := range names {
		retireAutomationJobs(db, `LOWER(TRIM(name))='`+strings.ReplaceAll(name, "'", "''")+`'`)
	}
}

func automationRetireEnabled() bool {
	return strings.TrimSpace(os.Getenv("GT4RENTS_MYSQL_PASSWORD")) != ""
}

func retireUnusedAutomationJobs(db *sql.DB) {
	if db == nil {
		return
	}
	retireAutomationJobsByName(db, retiredAutomationJobNames)
}

func retireAutomationJobs(db *sql.DB, where string) {
	rows, err := db.Query(`SELECT id, name FROM automation_jobs WHERE ` + where)
	if err != nil {
		return
	}
	type dropJob struct {
		id   int
		name string
	}
	var drop []dropJob
	for rows.Next() {
		var item dropJob
		if rows.Scan(&item.id, &item.name) == nil {
			drop = append(drop, item)
		}
	}
	rows.Close()
	for _, item := range drop {
		_, _ = db.Exec(`DELETE FROM automation_job_sites WHERE job_id=?`, item.id)
		if _, err := db.Exec(`DELETE FROM automation_jobs WHERE id=?`, item.id); err != nil {
			log.Printf("[automation] retire job %s: %v", item.name, err)
			continue
		}
		log.Printf("[automation] retired unused job %q", item.name)
	}
}

// ensureRankytoolsJobs seeds:
//  1. session/homepage — Storage PHPSESSID (check cookie first, login when dead)
//  2. Semrush → ryksm1 only (other Ranky tools follow via account_cookie_links / panel share)
//
// Credential must already exist in the panel UI. Default interval: 20 minutes.
func ensureRankytoolsJobs(db *sql.DB) {
	if db == nil {
		return
	}
	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='rankytools' ORDER BY id LIMIT 1`).Scan(&credID) != nil || credID <= 0 {
		return
	}
	interval := 20
	var homeInterval int
	if db.QueryRow(`SELECT interval_minutes FROM automation_jobs WHERE credential_id=? AND job_kind='session' ORDER BY id LIMIT 1`, credID).Scan(&homeInterval) == nil && homeInterval >= 5 {
		interval = homeInterval
	}
	now := time.Now().UTC().Format(time.RFC3339)
	next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)

	var sessionID int
	if db.QueryRow(`SELECT id FROM automation_jobs WHERE credential_id=? AND job_kind='session' ORDER BY id LIMIT 1`, credID).Scan(&sessionID) != nil || sessionID <= 0 {
		if _, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,0,0,?,1,1,?,'','','',?,?, 'session')`,
			"RankyTools Home", "rankytools", credID, interval, next, now, now); err != nil {
			log.Printf("[automation] rankytools home job: %v", err)
		} else {
			log.Printf("[automation] added RankyTools Home session job (interval=%dm)", interval)
		}
	} else {
		_, _ = db.Exec(`UPDATE automation_jobs SET name=? WHERE id=?`, "RankyTools Home", sessionID)
	}

	recloudID := func(prefix string) int {
		var id int
		_ = db.QueryRow(`SELECT id FROM websites
			WHERE kind='recloud' AND (lower(domain)=lower(?) OR lower(domain)=lower(?))
			ORDER BY CASE WHEN domain LIKE '%.upays.in' THEN 0 ELSE 1 END, id LIMIT 1`,
			prefix+".upays.in", prefix+".gt4rents.com").Scan(&id)
		return id
	}
	accountID := func(websiteID int) int {
		if websiteID <= 0 {
			return 0
		}
		var id int
		_ = db.QueryRow(`SELECT id FROM accounts WHERE website_id=? ORDER BY id LIMIT 1`, websiteID).Scan(&id)
		return id
	}
	ensureTool := func(name, prefix string) {
		websiteID := recloudID(prefix)
		if websiteID <= 0 {
			log.Printf("[automation] rankytools job %s skipped; website %s.* missing", name, prefix)
			return
		}
		var jobID int
		err := db.QueryRow(`SELECT id FROM automation_jobs WHERE credential_id=? AND target_website_id=? AND COALESCE(job_kind,'tool')='tool' ORDER BY id LIMIT 1`,
			credID, websiteID).Scan(&jobID)
		if err == nil && jobID > 0 {
			_, _ = db.Exec(`UPDATE automation_jobs SET name=? WHERE id=?`, name, jobID)
			return
		}
		if _, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,0,?,1,0,?,'','','',?,?, 'tool')`,
			name, "rankytools", credID, websiteID, interval, next, now, now); err != nil {
			log.Printf("[automation] rankytools job %s: %v", name, err)
			return
		}
		log.Printf("[automation] added RankyTools job %s → website %d (interval=%dm)", name, websiteID, interval)
	}
	ensureTool("RankyTools Semrush", "ryksm1")

	// Semrush is the single write target; other Ranky tools follow via panel cookie-share.
	semrushWebsiteID := recloudID("ryksm1")
	semrushAccountID := accountID(semrushWebsiteID)
	if semrushAccountID <= 0 {
		return
	}
	followers := []string{
		// rykcp (ChatGPT) excluded — tool taken offline; do not cookie-share into it.
		"rykmj", "rykus", "rykgm", "ryken", "ryksb", "ryksf", "rykns", "ryksz02", "ryksw",
	}
	for _, prefix := range followers {
		followerAccountID := accountID(recloudID(prefix))
		if followerAccountID <= 0 || followerAccountID == semrushAccountID {
			continue
		}
		_, _ = db.Exec(`DELETE FROM account_cookie_links WHERE follower_account_id=?`, followerAccountID)
		if _, err := db.Exec(`INSERT INTO account_cookie_links (follower_account_id, source_account_id, created_at) VALUES (?,?,?)`,
			followerAccountID, semrushAccountID, now); err != nil {
			log.Printf("[automation] rankytools cookie share %s: %v", prefix, err)
			continue
		}
		log.Printf("[automation] RankyTools cookie share: %s ← ryksm1 account %d", prefix, semrushAccountID)
	}
}

// writeRankytoolsSemrushCookie writes the homepage portal cookie to ryksm1 only.
// Followers (other ryk*) pick it up through account_cookie_links / shareCookieFrom.
func (s *server) writeRankytoolsCookies(portal []cookieJSON) (string, error) {
	raw, err := cookiesToJSON(portal)
	if err != nil {
		return "", err
	}
	var websiteID int
	err = s.db.QueryRow(`SELECT id FROM websites WHERE kind='recloud'
		AND (lower(domain)='ryksm1.upays.in' OR lower(domain)='ryksm1.gt4rents.com')
		ORDER BY CASE WHEN domain LIKE '%.upays.in' THEN 0 ELSE 1 END, id LIMIT 1`).Scan(&websiteID)
	if err != nil || websiteID <= 0 {
		return "", nil
	}
	site, ok := s.loadAutomationSite(websiteID)
	if !ok {
		return "", nil
	}
	accountID, err := s.writeAutomationAccountCookie(site, 0, raw)
	if err != nil {
		return "", err
	}
	s.shareCookieFrom(accountID)
	return "wrote portal cookie to " + strings.TrimSpace(site.Name), nil
}

// ensureChatGPTAmzPremiumJob seeds one isolated ChatGPT credential + tool job
// for cht.amzpremiumsoftware.com only (never touches recloud websites).
// Idempotent: once a ChatGPT job exists for that website, user edits stay untouched.
func ensureChatGPTAmzPremiumJob(db *sql.DB) {
	if db == nil {
		return
	}
	var websiteID int
	if err := db.QueryRow(`SELECT id FROM websites
		WHERE lower(domain)='cht.amzpremiumsoftware.com' AND COALESCE(kind,'') != 'recloud'
		ORDER BY id LIMIT 1`).Scan(&websiteID); err != nil || websiteID <= 0 {
		return
	}
	var existingJob int
	if db.QueryRow(`SELECT id FROM automation_jobs WHERE provider='chatgpt' AND target_website_id=? ORDER BY id LIMIT 1`, websiteID).Scan(&existingJob) == nil && existingJob > 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	next := time.Now().UTC().Add(5 * time.Minute).Format(time.RFC3339)

	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='chatgpt' AND lower(username)='amzpremium' ORDER BY id LIMIT 1`).Scan(&credID) != nil || credID <= 0 {
		res, err := db.Exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
			"ChatGPT AmzPremium", "chatgpt", "amzpremium", "", now, now)
		if err != nil {
			log.Printf("[automation] chatgpt amzpremium credential: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		credID = int(id)
	}
	if credID <= 0 {
		return
	}
	var accountID int
	_ = db.QueryRow(`SELECT id FROM accounts WHERE website_id=? ORDER BY id LIMIT 1`, websiteID).Scan(&accountID)
	if _, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
		VALUES (?,?,?,?,?,?,?,?,?,'','','',?,?, 'tool')`,
		"ChatGPT AmzPremium", "chatgpt", credID, websiteID, accountID, 5, 1, 0, next, now, now); err != nil {
		log.Printf("[automation] chatgpt amzpremium job: %v", err)
		return
	}
	log.Printf("[automation] added ChatGPT AmzPremium job (website=%d account=%d interval=5m)", websiteID, accountID)
}

// ensure5starseotoolsJobs keeps a single Home/session job for 5StarSeoTools:
// Storage PHPSESSID (check first, login when dead) + write the same cookie to fssm1.
// fssm2 follows via account_cookie_links / panel cookie pool — no separate Semrush tool job.
// Credential must already exist in the panel (created once). Jobs are idempotent.
func ensure5starseotoolsJobs(db *sql.DB) {
	if db == nil {
		return
	}
	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='5starseotools' ORDER BY id LIMIT 1`).Scan(&credID) != nil || credID <= 0 {
		return
	}
	interval := 20
	var homeInterval int
	if db.QueryRow(`SELECT interval_minutes FROM automation_jobs WHERE credential_id=? AND job_kind='session' ORDER BY id LIMIT 1`, credID).Scan(&homeInterval) == nil && homeInterval >= 5 {
		interval = homeInterval
	}
	now := time.Now().UTC().Format(time.RFC3339)
	next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)

	var sessionID int
	if db.QueryRow(`SELECT id FROM automation_jobs WHERE credential_id=? AND job_kind='session' ORDER BY id LIMIT 1`, credID).Scan(&sessionID) != nil || sessionID <= 0 {
		if _, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,0,0,?,1,1,?,'','','',?,?, 'session')`,
			"5StarSeoTools Home", "5starseotools", credID, interval, next, now, now); err != nil {
			log.Printf("[automation] 5starseotools home job: %v", err)
		} else {
			log.Printf("[automation] added 5StarSeoTools Home session job (interval=%dm)", interval)
		}
	} else {
		_, _ = db.Exec(`UPDATE automation_jobs SET name=? WHERE id=?`, "5StarSeoTools Home", sessionID)
	}

	// Drop any leftover per-tool jobs — Home alone owns Storage + fssm1 write.
	rows, err := db.Query(`SELECT id, name FROM automation_jobs
		WHERE credential_id=? AND COALESCE(job_kind,'tool')='tool'`, credID)
	if err == nil {
		type dropJob struct {
			id   int
			name string
		}
		var drop []dropJob
		for rows.Next() {
			var item dropJob
			if rows.Scan(&item.id, &item.name) == nil {
				drop = append(drop, item)
			}
		}
		rows.Close()
		for _, item := range drop {
			_, _ = db.Exec(`DELETE FROM automation_job_sites WHERE job_id=?`, item.id)
			if _, err := db.Exec(`DELETE FROM automation_jobs WHERE id=?`, item.id); err != nil {
				log.Printf("[automation] remove 5starseotools tool job %s: %v", item.name, err)
			} else {
				log.Printf("[automation] removed 5StarSeoTools tool job %q (Home-only)", item.name)
			}
		}
	}

	recloudID := func(prefix string) int {
		var id int
		_ = db.QueryRow(`SELECT id FROM websites
			WHERE kind='recloud' AND (lower(domain)=lower(?) OR lower(domain)=lower(?))
			ORDER BY CASE WHEN domain LIKE '%.upays.in' THEN 0 ELSE 1 END, id LIMIT 1`,
			prefix+".upays.in", prefix+".gt4rents.com").Scan(&id)
		return id
	}
	accountID := func(websiteID int) int {
		if websiteID <= 0 {
			return 0
		}
		var id int
		_ = db.QueryRow(`SELECT id FROM accounts WHERE website_id=? ORDER BY id LIMIT 1`, websiteID).Scan(&id)
		return id
	}

	semrushWebsiteID := recloudID("fssm1")
	semrushAccountID := accountID(semrushWebsiteID)
	if semrushAccountID <= 0 {
		return
	}
	for _, prefix := range []string{"fssm2"} {
		followerAccountID := accountID(recloudID(prefix))
		if followerAccountID <= 0 || followerAccountID == semrushAccountID {
			continue
		}
		_, _ = db.Exec(`DELETE FROM account_cookie_links WHERE follower_account_id=?`, followerAccountID)
		if _, err := db.Exec(`INSERT INTO account_cookie_links (follower_account_id, source_account_id, created_at) VALUES (?,?,?)`,
			followerAccountID, semrushAccountID, now); err != nil {
			log.Printf("[automation] 5starseotools cookie share %s: %v", prefix, err)
			continue
		}
		// Link alone is not enough — copy fssm1 cookie onto fssm2 and force active so claim works.
		if _, err := db.Exec(`UPDATE accounts f
			JOIN accounts s ON s.id=?
			SET f.cookie=s.cookie, f.status='active', f.failure_count=0, f.cookie_updated_at=?,
			    f.user_agent_id=s.user_agent_id, f.user_agent=s.user_agent
			WHERE f.id=? AND TRIM(COALESCE(s.cookie,''))<>''`,
			semrushAccountID, now, followerAccountID); err != nil {
			log.Printf("[automation] 5starseotools cookie copy %s: %v", prefix, err)
		}
		log.Printf("[automation] 5StarSeoTools cookie share: %s ← fssm1 account %d", prefix, semrushAccountID)
	}
}

// write5starseotoolsCookies writes the homepage portal cookie to fssm1 only.
// fssm2 picks it up through account_cookie_links / shareCookieFrom.
func (s *server) write5starseotoolsCookies(portal []cookieJSON) (string, error) {
	raw, err := cookiesToJSON(portal)
	if err != nil {
		return "", err
	}
	var websiteID int
	err = s.db.QueryRow(`SELECT id FROM websites WHERE kind='recloud'
		AND (lower(domain)='fssm1.upays.in' OR lower(domain)='fssm1.gt4rents.com')
		ORDER BY CASE WHEN domain LIKE '%.upays.in' THEN 0 ELSE 1 END, id LIMIT 1`).Scan(&websiteID)
	if err != nil || websiteID <= 0 {
		return "", nil
	}
	site, ok := s.loadAutomationSite(websiteID)
	if !ok {
		return "", nil
	}
	accountID, err := s.writeAutomationAccountCookie(site, 0, raw)
	if err != nil {
		return "", err
	}
	s.shareCookieFrom(accountID)
	return "wrote portal cookie to " + strings.TrimSpace(site.Name), nil
}

func automationPublicReason(err error) string {
	var page *automation.PageError
	if errors.As(err, &page) {
		return page.Public()
	}
	switch {
	case err == nil:
		return ""
	case errors.Is(err, errAutomationLoginPage):
		return errAutomationLoginPage.Error()
	case errors.Is(err, errAutomationRejected):
		return errAutomationRejected.Error()
	case errors.Is(err, errAutomationNoCookie):
		return errAutomationNoCookie.Error()
	case errors.Is(err, errAutomationDecrypt):
		return errAutomationDecrypt.Error()
	case errors.Is(err, errAutomationCSRF):
		return errAutomationCSRF.Error()
	case errors.Is(err, errAutomationTimeout):
		return errAutomationTimeout.Error()
	case errors.Is(err, errAutomationDenied):
		return errAutomationDenied.Error()
	case errors.Is(err, errAutomationUpstream):
		return errAutomationUpstream.Error()
	case errors.Is(err, errAutomationHomepage):
		return errAutomationHomepage.Error()
	case errors.Is(err, automation.ErrStoredCookie):
		return automation.ErrStoredCookie.Error()
	case errors.Is(err, automation.ErrCookieRejected):
		return automation.ErrCookieRejected.Error()
	case errors.Is(err, automation.ErrUserAgent):
		return automation.ErrUserAgent.Error()
	default:
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline") || strings.Contains(msg, "timed out") {
			return errAutomationTimeout.Error()
		}
		return errAutomationLoginPage.Error()
	}
}

func scrubAutomation(message string, secrets []string) string {
	for _, secret := range secrets {
		secret = strings.TrimSpace(secret)
		if len(secret) < 4 {
			continue
		}
		message = strings.ReplaceAll(message, secret, "")
	}
	message = strings.Join(strings.Fields(message), " ")
	if len(message) > 240 {
		message = message[:240]
	}
	return strings.TrimSpace(message)
}

type automationJobRow struct {
	ID              int
	Name            string
	Provider        string
	CredentialID    int
	CredentialName  string
	TargetWebsiteID int
	TargetAccountID int
	IntervalMinutes int
	Enabled         int
	Kind            string
}

type automationSite struct {
	ID       int
	ToolID   int
	Name     string
	Domain   string
	Kind     string
	Upstream string
}

func (s *server) pollAutomation() {
	// Restart / crash can leave running=1 forever — claim then silently skips (no logs, Run now dead).
	s.clearStuckAutomationJobs(0)
	for {
		s.clearStuckAutomationJobs(automationJobTimeout + 30*time.Second)
		s.drainAutomationSignals()
		s.runDueAutomationJobs()
		s.startQueuedAutomation()
		time.Sleep(2 * time.Second)
	}
}

// clearStuckAutomationJobs resets jobs left with running=1 after a crash or hung run.
// maxAge=0 clears every stuck row (startup). Otherwise only rows whose updated_at is older than maxAge.
func (s *server) clearStuckAutomationJobs(maxAge time.Duration) {
	s.ensureAutomationTables()
	if maxAge <= 0 {
		res, err := s.db.Exec(`UPDATE automation_jobs SET running=0, run_cause='', updated_at=? WHERE running=1`,
			time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			return
		}
		if n, _ := res.RowsAffected(); n > 0 {
			log.Printf("[automation] cleared %d stuck running job(s) on startup", n)
		}
		return
	}
	cutoff := time.Now().UTC().Add(-maxAge).Format(time.RFC3339)
	res, err := s.db.Exec(`UPDATE automation_jobs SET running=0, run_cause='', updated_at=?
		WHERE running=1 AND updated_at<>'' AND updated_at<?`, time.Now().UTC().Format(time.RFC3339), cutoff)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[automation] cleared %d stuck running job(s) older than %s", n, maxAge)
	}
}

func (s *server) runDueAutomationJobs() {
	s.ensureAutomationTables()
	now := time.Now().UTC().Format(time.RFC3339)
	rows, err := s.db.Query(`SELECT id, credential_id FROM automation_jobs
		WHERE enabled=1 AND (run_requested=1 OR (interval_minutes>0 AND next_run_at<=?) OR (interval_minutes>0 AND job_kind='session' AND TRIM(COALESCE(last_run_at,''))=''))
		ORDER BY credential_id, CASE WHEN job_kind='session' THEN 0 ELSE 1 END, id`, now)
	if err != nil {
		return
	}
	groups := map[int][]int{}
	var order []int
	for rows.Next() {
		var id, cred int
		if rows.Scan(&id, &cred) != nil {
			continue
		}
		if _, ok := groups[cred]; !ok {
			order = append(order, cred)
		}
		groups[cred] = append(groups[cred], id)
	}
	rows.Close()
	var wg sync.WaitGroup
	for _, cred := range order {
		wg.Add(1)
		ids := groups[cred]
		go func(credentialID int, jobIDs []int) {
			defer wg.Done()
			lock := automationCredLock(credentialID)
			lock.Lock()
			defer lock.Unlock()
			for _, id := range jobIDs {
				ctx, cancel := context.WithTimeout(context.Background(), automationJobTimeout)
				s.runAutomationJob(ctx, id)
				cancel()
			}
		}(cred, ids)
	}
	wg.Wait()
}

func (s *server) runFreshSessionJob(ctx context.Context, credentialID int) {
	var id int
	var lastRun string
	err := s.db.QueryRow(`SELECT id, COALESCE(last_run_at,'') FROM automation_jobs
		WHERE credential_id=? AND job_kind='session' AND enabled=1 AND interval_minutes>0
		ORDER BY id LIMIT 1`, credentialID).Scan(&id, &lastRun)
	if err != nil || id <= 0 || strings.TrimSpace(lastRun) != "" {
		return
	}
	s.runAutomationJob(ctx, id)
}

func (s *server) runAutomationJob(ctx context.Context, id int) {
	job, ok := s.loadAutomationJob(id)
	if !ok || job.Enabled != 1 {
		return
	}
	if job.Kind != "session" {
		s.runFreshSessionJob(ctx, job.CredentialID)
	}
	if !s.claimAutomationJob(job) {
		return
	}
	log.Printf("[automation] job %d %q start provider=%s kind=%s", job.ID, job.Name, job.Provider, job.Kind)
	var wakeWebsiteID int
	_ = s.db.QueryRow(`SELECT wake_website_id FROM automation_jobs WHERE id=?`, job.ID).Scan(&wakeWebsiteID)
	var site automationSite
	if job.Kind != "session" {
		var siteOK bool
		site, siteOK = s.loadAutomationSite(job.TargetWebsiteID)
		if !siteOK || (site.Kind == "recloud" && strings.TrimSpace(site.Upstream) == "") {
			s.failAutomation(job, errAutomationUpstream, nil)
			return
		}
		if site.Kind == "recloud_pool" && strings.TrimSpace(site.Upstream) == "" {
			var slotUpstream string
			_ = s.db.QueryRow(`SELECT upstream_url FROM recloud_pool_slots WHERE automation_job_id=? ORDER BY id ASC LIMIT 1`, job.ID).Scan(&slotUpstream)
			if strings.TrimSpace(slotUpstream) != "" {
				site.Upstream = strings.TrimSpace(slotUpstream)
			}
		}
	}
	var username, passwordEnc string
	err := s.db.QueryRow(`SELECT username, password_enc FROM automation_credentials WHERE id=?`, job.CredentialID).Scan(&username, &passwordEnc)
	if err != nil {
		log.Printf("[automation] job %d credential row missing", job.ID)
		s.failAutomation(job, errAutomationLoginPage, nil)
		return
	}
	password := ""
	if strings.TrimSpace(passwordEnc) != "" {
		password, err = decryptAutomation(passwordEnc)
		if err != nil {
			log.Printf("[automation] job %d credential could not be decrypted", job.ID)
			s.failAutomation(job, errAutomationDecrypt, nil)
			return
		}
	}
	if strings.TrimSpace(password) == "" && job.Provider != "ahrefs" && job.Provider != "chatgpt" && job.Provider != "sellthetrend" && job.Provider != "seoshope" && job.Provider != "amztoolsconsultant" && job.Provider != amzRecloudPoolProvider {
		log.Printf("[automation] job %d credential could not be decrypted", job.ID)
		s.failAutomation(job, errAutomationDecrypt, nil)
		return
	}
	secrets := []string{}
	if password != "" {
		secrets = append(secrets, password)
	}
	recipe, ok := recipeFor(job.Provider)
	if !ok {
		s.failAutomation(job, errAutomationLoginPage, secrets)
		return
	}
	userAgent := ""
	accountID := job.TargetAccountID
	if job.Provider == "ahrefs" && job.Kind != "session" {
		if accountID <= 0 {
			accountID = s.firstAutomationAccount(site.ID)
		}
		userAgent = s.readAccountUserAgent(accountID)
		if userAgent == "" {
			s.failAutomation(job, automation.ErrUserAgent, secrets)
			return
		}
	}
	if job.Provider == "chatgpt" && job.Kind != "session" {
		if accountID <= 0 {
			accountID = s.firstAutomationAccount(site.ID)
		}
		userAgent = s.readAccountUserAgent(accountID)
	}
	if cookieOnlyProvider(job.Provider) {
		if accountID = s.cookieOnlyAccount(job); accountID <= 0 {
			s.failAutomation(job, errNoCookieAccount, secrets)
			return
		}
		userAgent = s.readAccountUserAgent(accountID)
	}
	if job.Provider == "sellthetrend" && userAgent == "" {
		// The cookie must travel with the user agent of the browser it came from, never with a made-up one.
		s.failAutomation(job, automation.ErrUserAgent, secrets)
		return
	}
	ctx = automation.WithUserAgent(ctx, userAgent)
	accountCookie := ""
	var cookiePrint [32]byte
	if cookieOnlyProvider(job.Provider) {
		proxy, set := s.readAccountProxy(accountID)
		if set && proxy == nil {
			s.failAutomation(job, errAccountProxy, secrets)
			return
		}
		ctx = automation.WithProxy(ctx, proxy)
		secrets = append(secrets, proxySecrets(proxy)...)
		accountCookie = s.accountCookieText(accountID)
		cookiePrint = cookieFingerprint(accountCookie, userAgent, proxyText(proxy))
		if s.waitingForCookie(job, cookiePrint) {
			return
		}
	}
	if job.Provider == "chatgpt" {
		ctx = chatgpt.WithLoginEmail(ctx, username)
		var totpEnc string
		_ = s.db.QueryRow(`SELECT COALESCE(totp_enc,'') FROM automation_credentials WHERE id=?`, job.CredentialID).Scan(&totpEnc)
		if strings.TrimSpace(totpEnc) != "" {
			if key, derr := decryptAutomation(totpEnc); derr == nil && strings.TrimSpace(key) != "" {
				ctx = chatgpt.WithLoginTOTP(ctx, key)
				secrets = append(secrets, key, automation.CleanTOTPSecret(key))
			}
		}
	}
	stored := s.readAutomationCookies(job.CredentialID)
	if job.Provider == "ahrefs" && !cookieNamed(stored, "BSSESSID") {
		if fromAccount := s.readAccountCookies(accountID); cookieNamed(fromAccount, "BSSESSID") {
			stored = fromAccount
		}
	}
	if job.Provider == "chatgpt" {
		// Always prefer the linked Mapped Account cookie so whenever a reseller pastes a fresh cookie
		// in Accounts, the next automation run immediately picks it up instead of retrying an expired Storage copy.
		if fromAccount := s.readAccountCookies(accountID); cookieHasChatGPTSession(fromAccount) {
			stored = fromAccount
		}
	}
	if cookieOnlyProvider(job.Provider) {
		// Only the account cookie counts: customers use it and a fresh one is pasted there.
		stored = parseStoredCookies(accountCookie)
	}
	secrets = append(secrets, cookieValues(stored)...)
	log.Printf("[automation] job %d stored cookies %d [%s]", job.ID, len(stored), automation.Names(stored))
	portal := stored
	freshPortalLogin := false
	if len(stored) > 0 {
		valid, updated, checkErr := recipe.Check(ctx, stored)
		if checkErr != nil {
			log.Printf("[automation] job %d session check failed: %s", job.ID, automationPublicReason(checkErr))
			s.failAutomation(job, checkErr, secrets)
			return
		}
		if !valid && job.Provider == "chatgpt" {
			// The account cookie is dead but Storage may still hold a live session: reuse it instead of a new login.
			if saved := s.readAutomationCookies(job.CredentialID); cookieHasChatGPTSession(saved) && chatGPTSessionKey(saved) != chatGPTSessionKey(stored) {
				secrets = append(secrets, cookieValues(saved)...)
				if ok, fresh, err := recipe.Check(ctx, saved); err == nil && ok {
					log.Printf("[automation] job %d account cookie dead, storage session still live", job.ID)
					valid, updated, stored = true, fresh, saved
				}
			}
		}
		if valid {
			if len(updated) == 0 {
				updated = stored
			}
			if err := s.saveAutomationCookies(job.CredentialID, updated); err != nil {
				s.failAutomation(job, errAutomationLoginPage, secrets)
				return
			}
			s.writeAutomationLog(job, "info", "session still valid", secrets)
			log.Printf("[automation] job %d session still valid", job.ID)
			portal = updated
			signedOut.Delete(job.ID)
		} else if portal, err = s.loginForAutomationJob(ctx, recipe, job, username, password, secrets); err != nil {
			if cookieOnlyProvider(job.Provider) {
				signedOut.Store(job.ID, cookiePrint)
			}
			s.failAutomation(job, err, append(secrets, cookieValues(portal)...))
			return
		} else {
			// New homepage session — never "keep" stale tool cookies from the previous login.
			freshPortalLogin = true
		}
	} else if portal, err = s.loginForAutomationJob(ctx, recipe, job, username, password, secrets); err != nil {
		s.failAutomation(job, err, secrets)
		return
	} else {
		freshPortalLogin = true
	}
	secrets = append(secrets, cookieValues(portal)...)
	if job.Kind == "session" {
		message := "stored homepage cookie"
		if job.Provider == "amztoolsconsultant" {
			if extra, err := s.writeAmzDiamondCookie(portal); err == nil && extra != "" {
				message = message + "; " + extra
			}
		}
		if job.Provider == amzRecloudPoolProvider {
			raw, err := cookiesToJSON(amz.HomepageCookies(portal))
			if err == nil {
				if n := s.writeAmzRecloudPoolHomepage(raw); n > 0 {
					message = message + "; wrote " + strconv.Itoa(n) + " recloud pool slot(s)"
				}
			}
		}
		if job.Provider == "rankytools" {
			if extra, err := s.writeRankytoolsCookies(portal); err == nil && extra != "" {
				message = message + "; " + extra
			}
		}
		if job.Provider == "5starseotools" {
			if extra, err := s.write5starseotoolsCookies(portal); err == nil && extra != "" {
				message = message + "; " + extra
			}
		}
		s.writeAutomationLog(job, "info", message, secrets)
		s.finishAutomation(job, "ok", message)
		return
	}
	if strings.TrimSpace(site.Upstream) == "" {
		site.Upstream = "https://" + strings.TrimSpace(recipe.PortalHost())
	}
	if job.Provider == "seoshope" && site.Kind == "recloud_pool" {
		var message string
		var err error
		if isNoxSiteAuditRecloudPoolSite(site) || isNoxSiteAuditRecloudPoolJobName(job.Name) ||
			strings.Contains(strings.ToLower(job.Name), "site audit") {
			message, err = s.captureSeoshopeSiteAuditRecloudPool(ctx, job, portal, secrets, freshPortalLogin)
		} else {
			message, err = s.captureSeoshopeRecloudPool(ctx, job, portal, secrets, freshPortalLogin)
		}
		if err != nil {
			s.failAutomation(job, err, secrets)
			return
		}
		s.writeAutomationLog(job, "info", message, secrets)
		s.finishAutomation(job, "ok", message)
		return
	}
	if job.Provider == "noxtools" && site.Kind == "recloud_pool" {
		if isNoxSiteAuditRecloudPoolSite(site) || isNoxSiteAuditRecloudPoolJobName(job.Name) {
			ensureNoxSiteAuditRecloudPoolSlotsDB(s.db, job.ID, job.TargetWebsiteID)
			message, err := s.captureNoxSiteAuditRecloudPool(ctx, job, portal, secrets, freshPortalLogin)
			if err != nil {
				s.failAutomation(job, err, secrets)
				return
			}
			s.writeAutomationLog(job, "info", message, secrets)
			s.finishAutomation(job, "ok", message)
			return
		}
		ensureNoxRecloudPoolSlotsDB(s.db, job.ID, job.TargetWebsiteID)
		if strings.TrimSpace(site.Upstream) == "" || !strings.Contains(strings.ToLower(site.Upstream), "semrush.com.in") {
			site.Upstream = noxRecloudPoolUpstream
		}
	}
	if job.Provider == "markhor" && site.Kind == "recloud_pool" {
		s.failAutomation(job, errors.New("Markhor was removed from the Unified Recloud Pool"), secrets)
		return
	}
	if job.Provider == amzRecloudPoolProvider && site.Kind == "recloud_pool" {
		// Cookie-first only when we did NOT just mint a new homepage session.
		s.ensureAmzRecloudPoolSlot(job)
		if !freshPortalLogin {
			if kept, total := s.tryKeepHealthyRecloudSlotsForJob(job.ID); total > 0 && kept == total {
				message := "kept " + strconv.Itoa(kept) + " healthy recloud pool slot cookie(s)"
				s.writeAutomationLog(job, "info", message, secrets)
				s.finishAutomation(job, "ok", message)
				return
			}
		}
		// aMember homepage session is enough for sr02 — no separate Semrush capture step.
		raw, err := cookiesToJSON(amz.HomepageCookies(portal))
		if err != nil || strings.TrimSpace(raw) == "" {
			s.failAutomation(job, errAutomationNoCookie, secrets)
			return
		}
		poolUpdated := s.writeRecloudPoolCookiesForJob(job.ID, raw)
		if poolUpdated == 0 {
			s.failAutomation(job, errAutomationUpstream, append(secrets, raw))
			return
		}
		message := "updated " + strconv.Itoa(poolUpdated) + " recloud pool slot(s) from homepage session"
		s.writeAutomationLog(job, "info", message, append(secrets, raw))
		s.finishAutomation(job, "ok", message)
		return
	}
	if site.Kind == "recloud_pool" && !freshPortalLogin {
		// Cookie-first: probe tool home before Capture. Skip after a fresh portal login —
		// Markhor especially must write the new PHPSESSID or mh_bp enroll stays signed_out.
		if kept, total := s.tryKeepHealthyRecloudSlotsForJob(job.ID); total > 0 && kept == total {
			message := "kept " + strconv.Itoa(kept) + " healthy recloud pool slot cookie(s)"
			s.writeAutomationLog(job, "info", message, secrets)
			s.finishAutomation(job, "ok", message)
			return
		}
	} else if site.Kind == "recloud_pool" && freshPortalLogin {
		log.Printf("[automation] job %d fresh portal login — skipping cookie-first keep, capturing tool cookies", job.ID)
	}
	log.Printf("[automation] job %d capture %s", job.ID, automation.Where(site.Upstream))
	tool, err := recipe.Capture(ctx, portal, site.Upstream)
	if (err != nil && (errors.Is(err, errAutomationLoginPage) || errors.Is(err, automation.ErrLoginPage) || errors.Is(err, automation.ErrCookieRejected))) || len(tool) == 0 {
		// Storage looked fine but the tool gate bounced — refresh homepage session once, then retry.
		log.Printf("[automation] job %d tool needs fresh homepage session", job.ID)
		s.writeAutomationLog(job, "info", "tool login page; refreshing homepage session", secrets)
		refreshed, loginErr := s.loginForAutomationJob(ctx, recipe, job, username, password, secrets)
		if loginErr != nil {
			if err != nil {
				s.failAutomation(job, err, secrets)
			} else {
				s.failAutomation(job, errAutomationLoginPage, secrets)
			}
			return
		}
		portal = refreshed
		secrets = append(secrets, cookieValues(portal)...)
		tool, err = recipe.Capture(ctx, portal, site.Upstream)
	}
	if err != nil {
		s.failAutomation(job, err, secrets)
		return
	}
	if len(tool) == 0 {
		s.failAutomation(job, errAutomationLoginPage, secrets)
		return
	}
	raw, err := automationAccountBody(recipe, tool)
	if err != nil || strings.TrimSpace(raw) == "" {
		s.failAutomation(job, errAutomationLoginPage, append(secrets, cookieValues(tool)...))
		return
	}
	poolUpdated := s.writeRecloudPoolCookiesForJob(job.ID, raw)
	var message string
	if site.Kind == "recloud_pool" {
		if poolUpdated == 0 {
			s.failAutomation(job, errAutomationUpstream, append(secrets, raw))
			return
		}
		message = "updated " + strconv.Itoa(poolUpdated) + " recloud pool slot(s)"
	} else {
		if cookieOnlyProvider(job.Provider) && s.accountCookieText(accountID) != accountCookie {
			s.writeAutomationLog(job, "info", errCookieChanged.Error(), nil)
			s.finishAutomation(job, "ok", errCookieChanged.Error())
			return
		}
		accountID, err = s.writeAutomationAccountCookie(site, accountID, raw)
		if err != nil {
			s.failAutomation(job, errAutomationLoginPage, append(secrets, raw))
			return
		}
		s.shareCookieFrom(accountID)
		message = "wrote cookie to " + strings.TrimSpace(site.Name)
		if poolUpdated > 0 {
			message = message + "; updated " + strconv.Itoa(poolUpdated) + " recloud pool slot(s)"
		}
	}
	s.writeAutomationLog(job, "info", message, append(secrets, raw))
	if job.Provider == "ahrefs" {
		if extra := s.writeAhrefsCopies(job, site, raw, recipe.PortalHost()); extra != "" {
			message = message + "; " + extra
		}
	}
	if wakeWebsiteID > 0 && wakeWebsiteID != site.ID {
		if wakeMessage := s.captureAutomationWake(ctx, recipe, job, portal, wakeWebsiteID, secrets); wakeMessage != "" {
			message = message + "; " + wakeMessage
		}
	}
	s.finishAutomation(job, "ok", message)
}

func (s *server) captureSeoshopeRecloudPool(ctx context.Context, job automationJobRow, portal []cookieJSON, secrets []string, forceCapture bool) (string, error) {
	s.ensureSeoshopeRecloudSlots(job)
	rows, err := s.db.Query(`SELECT id, label, COALESCE(pool_group,'') FROM recloud_pool_slots
		WHERE automation_job_id=? ORDER BY id ASC`, job.ID)
	if err != nil {
		return "", errAutomationUpstream
	}
	type slotRow struct {
		id    int
		label string
		group string
	}
	var slots []slotRow
	for rows.Next() {
		var row slotRow
		if rows.Scan(&row.id, &row.label, &row.group) == nil {
			slots = append(slots, row)
		}
	}
	rows.Close()
	if len(slots) == 0 {
		return "", errAutomationUpstream
	}

	// Cookie-first: keep any slot whose Semrush home still works; only login-launch the rest.
	// After a fresh portal login, skip keep so new portal session drives Capture.
	keptIDs := map[int]bool{}
	updated := 0
	parts := make([]string, 0, len(slots))
	if !forceCapture {
		for _, slot := range slots {
			acct := seoshope.AcctFromPoolGroup(slot.group)
			if acct == 0 {
				continue
			}
			if s.tryKeepHealthyRecloudSlot(slot.id) {
				keptIDs[slot.id] = true
				updated++
				parts = append(parts, "acct"+strconv.Itoa(acct)+"=kept")
				log.Printf("[automation] seoshope job %d slot #%d (%s) acct=%d cookie healthy — kept", job.ID, slot.id, slot.label, acct)
			}
		}
		if len(keptIDs) == len(slots) {
			return "kept " + strconv.Itoa(updated) + " seoshope slot cookie(s) [" + strings.Join(parts, ", ") + "]", nil
		}
	}

	available, err := seoshope.AvailableAccts(ctx)
	if err != nil {
		if updated > 0 {
			return "kept " + strconv.Itoa(updated) + " seoshope slot(s); capture skipped (status API): " + strings.Join(parts, ", "), nil
		}
		return "", err
	}
	avail := map[int]bool{}
	for _, acct := range available {
		avail[acct] = true
	}
	var lastErr error
	for _, slot := range slots {
		acct := seoshope.AcctFromPoolGroup(slot.group)
		if acct == 0 || keptIDs[slot.id] {
			continue
		}
		if !avail[acct] {
			s.markRecloudPoolSlotCooldown(slot.id, "Seoshope acct "+strconv.Itoa(acct)+" busy / unavailable (silent auto-check every 30s)")
			parts = append(parts, "acct"+strconv.Itoa(acct)+"=busy")
			log.Printf("[automation] seoshope job %d slot #%d (%s) acct=%d busy -> cooldown", job.ID, slot.id, slot.label, acct)
			continue
		}
		tool, cerr := seoshope.CaptureAcct(ctx, portal, acct)
		if cerr != nil {
			lastErr = cerr
			s.markRecloudPoolSlotDown(slot.id, "Seoshope acct "+strconv.Itoa(acct)+" capture failed: "+automationPublicReason(cerr))
			parts = append(parts, "acct"+strconv.Itoa(acct)+"=fail")
			secrets = append(secrets, cookieValues(tool)...)
			log.Printf("[automation] seoshope job %d slot #%d acct=%d capture failed: %v", job.ID, slot.id, acct, cerr)
			continue
		}
		raw, jerr := cookiesToJSON(tool)
		if jerr != nil || strings.TrimSpace(raw) == "" {
			s.markRecloudPoolSlotDown(slot.id, "Seoshope acct "+strconv.Itoa(acct)+" empty cookie")
			parts = append(parts, "acct"+strconv.Itoa(acct)+"=empty")
			continue
		}
		secrets = append(secrets, raw)
		if s.writeRecloudPoolCookieForSlot(slot.id, raw) {
			updated++
			parts = append(parts, "acct"+strconv.Itoa(acct)+"=ok")
			log.Printf("[automation] seoshope job %d slot #%d (%s) acct=%d updated via login launch", job.ID, slot.id, slot.label, acct)
		}
	}
	if updated == 0 {
		if lastErr != nil {
			return "", lastErr
		}
		return "", errAutomationNoCookie
	}
	return "updated " + strconv.Itoa(updated) + " seoshope slot(s) [" + strings.Join(parts, ", ") + "]", nil
}

const (
	amzRecloudPoolProvider = "amz_sr02"
	amzRecloudPoolGroup    = "amz_sr02"
	amzRecloudPoolUpstream = "https://sr02.amztoolsconsultant.com"
	amzRecloudPoolLabel    = "Server 12"
)

// ensureAmzRecloudPoolJob seeds a SEPARATE Semrush-pool credential (amz_sr02).
// Never touches AmzToolsConsultant Home / Shared / Keepa (provider amztoolsconsultant).
func recloudPoolWebsiteID(db *sql.DB) int {
	if db == nil {
		return 0
	}
	var wid int
	if db.QueryRow(`SELECT id FROM websites
		WHERE LOWER(COALESCE(kind,'')) = 'recloud_pool'
		  AND (LOWER(TRIM(COALESCE(access_slug,''))) = 'smrsrcp'
		       OR LOWER(TRIM(COALESCE(domain,''))) LIKE '%smrsrcp%')
		ORDER BY id ASC LIMIT 1`).Scan(&wid) == nil && wid > 0 {
		return wid
	}
	if db.QueryRow(`SELECT id FROM websites WHERE LOWER(COALESCE(kind,'')) = 'recloud_pool' ORDER BY id ASC LIMIT 1`).Scan(&wid) == nil {
		return wid
	}
	return 0
}

func ensureAmzRecloudPoolJob(db *sql.DB) {
	if db == nil {
		return
	}
	wid := recloudPoolWebsiteID(db)
	if wid <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider=? ORDER BY id LIMIT 1`, amzRecloudPoolProvider).Scan(&credID) != nil || credID <= 0 {
		// Migrate Semrush login off the shared amztoolsconsultant credential if present.
		var legacyID int
		var legacyUser, legacyPass string
		_ = db.QueryRow(`SELECT id, COALESCE(username,''), COALESCE(password_enc,'') FROM automation_credentials
			WHERE provider='amztoolsconsultant' ORDER BY id LIMIT 1`).Scan(&legacyID, &legacyUser, &legacyPass)
		user := strings.TrimSpace(legacyUser)
		if user == "" {
			user = "SAN_726"
		}
		res, err := db.Exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at)
			VALUES (?,?,?,?,?,?)`, "Amz Semrush Pool", amzRecloudPoolProvider, user, legacyPass, now, now)
		if err != nil {
			log.Printf("[automation] amz_sr02 credential: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		credID = int(id)
		log.Printf("[automation] added Amz Semrush Pool credential #%d (provider %s)", credID, amzRecloudPoolProvider)
		if legacyID > 0 {
			log.Printf("[automation] NOTE: credential #%d (amztoolsconsultant) may still have Semrush username %q — set the Keepa/Home portal password in the panel", legacyID, user)
			// Detach pool tool jobs from ATC credential so Home/Keepa keep their own Storage.
			if res, err := db.Exec(`UPDATE automation_jobs
				SET provider=?, credential_id=?, name=CASE
					WHEN COALESCE(job_kind,'tool')='session' THEN name
					ELSE 'Amz Semrush Pool (sr02)' END, updated_at=?
				WHERE credential_id=? AND COALESCE(job_kind,'tool')='tool' AND target_website_id=?`,
				amzRecloudPoolProvider, credID, now, legacyID, wid); err != nil {
				log.Printf("[automation] migrate amz pool tool job: %v", err)
			} else if n, _ := res.RowsAffected(); n > 0 {
				log.Printf("[automation] moved %d Amz Semrush pool job(s) off amztoolsconsultant → amz_sr02", n)
			}
			// Copy Storage so pool can keep cookie-first until next login.
			var stored string
			_ = db.QueryRow(`SELECT COALESCE(cookies_json,'') FROM automation_storage WHERE credential_id=? ORDER BY updated_at DESC LIMIT 1`, legacyID).Scan(&stored)
			if strings.TrimSpace(stored) != "" {
				_, _ = db.Exec(`INSERT INTO automation_storage (credential_id, cookies_json, updated_at, user_agent) VALUES (?,?,?,?)`,
					credID, strings.TrimSpace(stored), now, "")
			}
		}
	}

	ensureAmzPoolJob := func(name, kind string, targetWid int) int {
		var jobID int
		q := `SELECT id FROM automation_jobs WHERE credential_id=? AND COALESCE(job_kind,'tool')=?`
		args := []any{credID, kind}
		if kind == "tool" {
			q += ` AND target_website_id=?`
			args = append(args, targetWid)
		}
		q += ` ORDER BY id LIMIT 1`
		if db.QueryRow(q, args...).Scan(&jobID) == nil && jobID > 0 {
			_, _ = db.Exec(`UPDATE automation_jobs SET name=?, provider=? WHERE id=?`, name, amzRecloudPoolProvider, jobID)
			return jobID
		}
		// Also reclaim any leftover pool tool still on amztoolsconsultant.
		if kind == "tool" && targetWid > 0 {
			if db.QueryRow(`SELECT id FROM automation_jobs
				WHERE provider='amztoolsconsultant' AND COALESCE(job_kind,'tool')='tool' AND target_website_id=?
				ORDER BY id LIMIT 1`, targetWid).Scan(&jobID) == nil && jobID > 0 {
				_, _ = db.Exec(`UPDATE automation_jobs SET name=?, provider=?, credential_id=? WHERE id=?`,
					name, amzRecloudPoolProvider, credID, jobID)
				log.Printf("[automation] reassigned leftover Amz pool job #%d → amz_sr02", jobID)
				return jobID
			}
		}
		interval := 22
		next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
		res, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,0,?,1,0,?,'','','',?,?,?)`,
			name, amzRecloudPoolProvider, credID, targetWid, interval, next, now, now, kind)
		if err != nil {
			log.Printf("[automation] amz_sr02 job %s: %v", name, err)
			return 0
		}
		id, _ := res.LastInsertId()
		log.Printf("[automation] added job %s → website %d", name, targetWid)
		return int(id)
	}
	_ = ensureAmzPoolJob("Amz Semrush Pool Home", "session", 0)
	toolJobID := ensureAmzPoolJob("Amz Semrush Pool (sr02)", "tool", wid)
	if toolJobID <= 0 {
		return
	}
	ensureAmzRecloudPoolSlotDB(db, toolJobID, wid)
	var stored string
	_ = db.QueryRow(`SELECT COALESCE(cookies_json,'') FROM automation_storage WHERE credential_id=? ORDER BY updated_at DESC LIMIT 1`, credID).Scan(&stored)
	if strings.TrimSpace(stored) == "" {
		var slotCookie string
		_ = db.QueryRow(`SELECT COALESCE(cookie,'') FROM recloud_pool_slots WHERE website_id=? AND pool_group=? LIMIT 1`, wid, amzRecloudPoolGroup).Scan(&slotCookie)
		if strings.TrimSpace(slotCookie) != "" {
			_, _ = db.Exec(`INSERT INTO automation_storage (credential_id, cookies_json, updated_at, user_agent) VALUES (?,?,?,?)`,
				credID, strings.TrimSpace(slotCookie), now, "")
			log.Printf("[automation] seeded amz_sr02 storage from %s pool slot", amzRecloudPoolLabel)
		}
	}
}

func ensureAmzRecloudPoolSlotDB(db *sql.DB, jobID, websiteID int) {
	if db == nil || jobID <= 0 || websiteID <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var id int
	_ = db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND pool_group=? LIMIT 1`, websiteID, amzRecloudPoolGroup).Scan(&id)
	if id <= 0 {
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots
			WHERE website_id=? AND lower(upstream_url) LIKE '%sr02.amztoolsconsultant.com%'
			ORDER BY id ASC LIMIT 1`, websiteID).Scan(&id)
	}
	if id > 0 {
		_, _ = db.Exec(`UPDATE recloud_pool_slots
			SET label=?, upstream_url=?, automation_job_id=?, pool_group=?, last_checked_at=?
			WHERE id=?`, amzRecloudPoolLabel, amzRecloudPoolUpstream, jobID, amzRecloudPoolGroup, now, id)
		return
	}
	_, _ = db.Exec(`INSERT INTO recloud_pool_slots
		(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
		VALUES (?,?,?,'','',?,?,0,'healthy','',0,?,?)`,
		websiteID, amzRecloudPoolLabel, amzRecloudPoolUpstream, jobID, amzRecloudPoolGroup, now, now)
}

func (s *server) ensureAmzRecloudPoolSlot(job automationJobRow) {
	if job.TargetWebsiteID <= 0 || job.ID <= 0 {
		return
	}
	ensureAmzRecloudPoolSlotDB(s.db, job.ID, job.TargetWebsiteID)
}

const (
	noxRecloudPoolGroup    = "nox_semrush"
	noxRecloudPoolUpstream = "https://1.semrush.com.in"
	noxRecloudPoolLabel    = "Server 6"

	noxSiteAuditRecloudPoolGroup    = "nox_siteaudit"
	noxSiteAuditRecloudPoolUpstream = "https://siteaudit1.semrush.com.in"
	noxSiteAuditRecloudPoolLabel    = "Nox Audit 1"
	noxSiteAuditRecloudPoolSlug     = "saudrcp"
)

func siteAuditRecloudPoolWebsiteID(db *sql.DB) int {
	if db == nil {
		return 0
	}
	var wid int
	if db.QueryRow(`SELECT id FROM websites
		WHERE LOWER(COALESCE(kind,'')) = 'recloud_pool'
		  AND (LOWER(TRIM(COALESCE(access_slug,''))) = ?
		       OR LOWER(TRIM(COALESCE(domain,''))) LIKE ?)
		ORDER BY id ASC LIMIT 1`, noxSiteAuditRecloudPoolSlug, "%"+noxSiteAuditRecloudPoolSlug+"%").Scan(&wid) == nil && wid > 0 {
		return wid
	}
	return 0
}

func isNoxSiteAuditRecloudPoolSite(site automationSite) bool {
	dom := strings.ToLower(strings.TrimSpace(site.Domain))
	up := strings.ToLower(strings.TrimSpace(site.Upstream))
	return strings.Contains(dom, noxSiteAuditRecloudPoolSlug) ||
		strings.Contains(up, "siteaudit")
}

func isNoxSiteAuditRecloudPoolJobName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return strings.Contains(n, "site audit pool") || strings.Contains(n, "siteaudit pool")
}

// ensureNoxSiteAuditRecloudPoolJob seeds Nox Site Audit recloud pool (separate from Semrush toolkit pool).
// Live Nox gateways: siteaudit1–3 only (siteaudit4+ 404).
func ensureNoxSiteAuditRecloudPoolJob(db *sql.DB) {
	if db == nil {
		return
	}
	wid := siteAuditRecloudPoolWebsiteID(db)
	if wid <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='noxtools' ORDER BY id LIMIT 1`).Scan(&credID) != nil || credID <= 0 {
		return
	}
	var jobID int
	_ = db.QueryRow(`SELECT id FROM automation_jobs
		WHERE credential_id=? AND COALESCE(job_kind,'tool')='tool' AND target_website_id=?
		  AND (LOWER(TRIM(name)) LIKE '%site audit pool%' OR LOWER(TRIM(name)) LIKE '%siteaudit pool%')
		ORDER BY id LIMIT 1`, credID, wid).Scan(&jobID)
	if jobID <= 0 {
		_ = db.QueryRow(`SELECT id FROM automation_jobs
			WHERE credential_id=? AND COALESCE(job_kind,'tool')='tool' AND target_website_id=?
			ORDER BY id LIMIT 1`, credID, wid).Scan(&jobID)
	}
	if jobID <= 0 {
		interval := 20
		next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
		res, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,0,?,1,0,?,'','','',?,?,?)`,
			"Nox Site Audit Pool", "noxtools", credID, wid, interval, next, now, now, "tool")
		if err != nil {
			log.Printf("[automation] nox siteaudit recloud pool job: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		jobID = int(id)
		log.Printf("[automation] added Nox Site Audit Pool job #%d → website %d", jobID, wid)
	} else {
		_, _ = db.Exec(`UPDATE automation_jobs SET name=? WHERE id=?`, "Nox Site Audit Pool", jobID)
	}
	ensureNoxSiteAuditRecloudPoolSlotsDB(db, jobID, wid)
}

func ensureNoxSiteAuditRecloudPoolSlotsDB(db *sql.DB, jobID, websiteID int) {
	if db == nil || jobID <= 0 || websiteID <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var sourceID int
	_ = db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND pool_group=? LIMIT 1`, websiteID, noxSiteAuditRecloudPoolGroup).Scan(&sourceID)
	if sourceID <= 0 {
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots
			WHERE website_id=? AND lower(upstream_url) LIKE '%://siteaudit1.semrush.com.in%'
			ORDER BY id ASC LIMIT 1`, websiteID).Scan(&sourceID)
	}
	if sourceID <= 0 {
		res, err := db.Exec(`INSERT INTO recloud_pool_slots
			(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
			VALUES (?,?,?,'','',?,?,0,'healthy','',0,?,?)`,
			websiteID, noxSiteAuditRecloudPoolLabel, noxSiteAuditRecloudPoolUpstream, jobID, noxSiteAuditRecloudPoolGroup, now, now)
		if err != nil {
			log.Printf("[automation] nox siteaudit pool source slot: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		sourceID = int(id)
	} else {
		_, _ = db.Exec(`UPDATE recloud_pool_slots
			SET label=?, upstream_url=?, automation_job_id=?, pool_group=?, pool_source_id=0, last_checked_at=?
			WHERE id=?`, noxSiteAuditRecloudPoolLabel, noxSiteAuditRecloudPoolUpstream, jobID, noxSiteAuditRecloudPoolGroup, now, sourceID)
	}

	for _, f := range []struct {
		label string
		url   string
	}{
		{"Nox Audit 2", "https://siteaudit2.semrush.com.in"},
		{"Nox Audit 3", "https://siteaudit3.semrush.com.in"},
	} {
		var fid int
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND lower(upstream_url)=? LIMIT 1`,
			websiteID, strings.ToLower(f.url)).Scan(&fid)
		if fid <= 0 {
			_, err := db.Exec(`INSERT INTO recloud_pool_slots
				(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
				VALUES (?,?,?,'','',0,'',?,'healthy','',0,?,?)`,
				websiteID, f.label, f.url, sourceID, now, now)
			if err != nil {
				log.Printf("[automation] nox siteaudit pool follower %s: %v", f.label, err)
				continue
			}
		} else {
			_, _ = db.Exec(`UPDATE recloud_pool_slots
				SET label=?, automation_job_id=0, pool_group='', pool_source_id=?, last_checked_at=?
				WHERE id=?`, f.label, sourceID, now, fid)
		}
	}

	// Do NOT copy Audit 1 cookie onto Audit 2/3 — Nox siteaudit hosts need their own
	// launch/proxy_token; a shared token often lands as Semrush "unlogged" on other hosts.
}

// captureNoxSiteAuditRecloudPool captures each Audit N slot separately and only keeps
// hosts that probe as logged-in (trial/member). Unlogged hosts go to cooldown.
func (s *server) captureNoxSiteAuditRecloudPool(ctx context.Context, job automationJobRow, portal []cookieJSON, secrets []string, forceCapture bool) (string, error) {
	ensureNoxSiteAuditRecloudPoolSlotsDB(s.db, job.ID, job.TargetWebsiteID)
	rows, err := s.db.Query(`SELECT id, label, COALESCE(upstream_url,''), COALESCE(pool_source_id,0)
		FROM recloud_pool_slots
		WHERE website_id=? AND (automation_job_id=? OR pool_source_id IN (
			SELECT id FROM recloud_pool_slots WHERE automation_job_id=? AND website_id=?
		))
		ORDER BY CASE WHEN automation_job_id=? THEN 0 ELSE 1 END, id ASC`,
		job.TargetWebsiteID, job.ID, job.ID, job.TargetWebsiteID, job.ID)
	if err != nil {
		return "", errAutomationUpstream
	}
	type slotRow struct {
		id       int
		label    string
		upstream string
	}
	var slots []slotRow
	for rows.Next() {
		var row slotRow
		var srcID int
		if rows.Scan(&row.id, &row.label, &row.upstream, &srcID) == nil {
			slots = append(slots, row)
		}
	}
	rows.Close()
	if len(slots) == 0 {
		return "", errAutomationUpstream
	}

	recipe := noxtools.Recipe{}
	keptIDs := map[int]bool{}
	updated := 0
	parts := make([]string, 0, len(slots))
	if !forceCapture {
		for _, slot := range slots {
			if s.tryKeepHealthyRecloudSlot(slot.id) {
				keptIDs[slot.id] = true
				updated++
				parts = append(parts, strings.TrimSpace(slot.label)+"=kept")
			}
		}
		if len(keptIDs) == len(slots) {
			return "kept " + strconv.Itoa(updated) + " siteaudit slot cookie(s) [" + strings.Join(parts, ", ") + "]", nil
		}
	}

	for _, slot := range slots {
		if keptIDs[slot.id] {
			continue
		}
		up := strings.TrimSpace(slot.upstream)
		if up == "" {
			continue
		}
		captureURL := strings.TrimRight(up, "/") + "/siteaudit/"
		tool, cerr := recipe.Capture(ctx, portal, captureURL)
		if cerr != nil {
			s.markRecloudPoolSlotDown(slot.id, "Site Audit capture failed: "+automationPublicReason(cerr))
			parts = append(parts, strings.TrimSpace(slot.label)+"=fail")
			secrets = append(secrets, cookieValues(tool)...)
			log.Printf("[automation] nox siteaudit job %d slot #%d (%s) capture failed: %v", job.ID, slot.id, slot.label, cerr)
			continue
		}
		raw, jerr := cookiesToJSON(tool)
		if jerr != nil || strings.TrimSpace(raw) == "" {
			s.markRecloudPoolSlotDown(slot.id, "Site Audit empty cookie")
			parts = append(parts, strings.TrimSpace(slot.label)+"=empty")
			continue
		}
		ok, kind, reason := probeRecloudSlot(up, raw, "")
		if !ok {
			if kind == "upstream_logged_out" {
				s.markRecloudPoolSlotCooldown(slot.id, "Site Audit unlogged / guest: "+reason)
			} else {
				s.markRecloudPoolSlotDown(slot.id, "Site Audit probe failed: "+reason)
			}
			parts = append(parts, strings.TrimSpace(slot.label)+"=unlogged")
			secrets = append(secrets, raw)
			log.Printf("[automation] nox siteaudit job %d slot #%d (%s) probe %s (%s)", job.ID, slot.id, slot.label, kind, reason)
			continue
		}
		secrets = append(secrets, raw)
		if s.writeRecloudPoolCookieForSlot(slot.id, raw) {
			updated++
			parts = append(parts, strings.TrimSpace(slot.label)+"=ok")
			log.Printf("[automation] nox siteaudit job %d slot #%d (%s) updated", job.ID, slot.id, slot.label)
		}
	}
	if updated == 0 {
		return "", errAutomationNoCookie
	}
	return "updated " + strconv.Itoa(updated) + " siteaudit slot(s) [" + strings.Join(parts, ", ") + "]", nil
}

// ensureSeoshopeSiteAuditRecloudPoolJob seeds Seoshope Site Audit slots on saudrcp
// (alongside Nox Audit 1–3). Uses the same Seoshope Home portal cookie as Semrush toolkit.
func ensureSeoshopeSiteAuditRecloudPoolJob(db *sql.DB) {
	if db == nil {
		return
	}
	wid := siteAuditRecloudPoolWebsiteID(db)
	if wid <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='seoshope' ORDER BY id LIMIT 1`).Scan(&credID) != nil || credID <= 0 {
		// Semrush pool ensure creates the credential; retry after that seed.
		return
	}
	var jobID int
	_ = db.QueryRow(`SELECT id FROM automation_jobs
		WHERE credential_id=? AND COALESCE(job_kind,'tool')='tool' AND target_website_id=?
		  AND (LOWER(TRIM(name)) LIKE '%site audit%' OR LOWER(TRIM(name)) LIKE '%siteaudit%')
		ORDER BY id LIMIT 1`, credID, wid).Scan(&jobID)
	if jobID <= 0 {
		interval := 20
		next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
		res, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,0,?,1,0,?,'','','',?,?,?)`,
			"Seoshope Site Audit Pool", "seoshope", credID, wid, interval, next, now, now, "tool")
		if err != nil {
			log.Printf("[automation] seoshope siteaudit recloud pool job: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		jobID = int(id)
		log.Printf("[automation] added Seoshope Site Audit Pool job #%d → website %d", jobID, wid)
	} else {
		_, _ = db.Exec(`UPDATE automation_jobs SET name=?, enabled=1, updated_at=? WHERE id=?`,
			"Seoshope Site Audit Pool", now, jobID)
	}
	(&server{db: db}).ensureSeoshopeSiteAuditRecloudSlots(automationJobRow{ID: jobID, TargetWebsiteID: wid})
}

func (s *server) ensureSeoshopeSiteAuditRecloudSlots(job automationJobRow) {
	wid := job.TargetWebsiteID
	if wid <= 0 || s == nil || s.db == nil {
		return
	}
	upstream := seoshope.DefaultAuditUpstream()
	now := time.Now().UTC().Format(time.RFC3339)
	for acct := 1; acct <= seoshope.MaxAuditAccounts(); acct++ {
		group := seoshope.AuditPoolGroupForAcct(acct)
		label := "SH Audit " + strconv.Itoa(acct)
		var id int
		_ = s.db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND pool_group=? LIMIT 1`, wid, group).Scan(&id)
		if id > 0 {
			_, _ = s.db.Exec(`UPDATE recloud_pool_slots
				SET label=?, upstream_url=?, automation_job_id=?, pool_group=?, pool_source_id=0, last_checked_at=?
				WHERE id=?`, label, upstream, job.ID, group, now, id)
			continue
		}
		_, _ = s.db.Exec(`INSERT INTO recloud_pool_slots
			(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
			VALUES (?,?,?,'','',?,?,0,'healthy','',0,?,?)`,
			wid, label, upstream, job.ID, group, now, now)
	}
}

// captureSeoshopeSiteAuditRecloudPool captures per-acct sr_gate via /semaudit?acct=N.
// Homepage (session) portal cookie is shared — tool cookies are NOT shared across accts.
func (s *server) captureSeoshopeSiteAuditRecloudPool(ctx context.Context, job automationJobRow, portal []cookieJSON, secrets []string, forceCapture bool) (string, error) {
	s.ensureSeoshopeSiteAuditRecloudSlots(job)
	rows, err := s.db.Query(`SELECT id, label, COALESCE(pool_group,'') FROM recloud_pool_slots
		WHERE automation_job_id=? ORDER BY id ASC`, job.ID)
	if err != nil {
		return "", errAutomationUpstream
	}
	type slotRow struct {
		id    int
		label string
		group string
	}
	var slots []slotRow
	for rows.Next() {
		var row slotRow
		if rows.Scan(&row.id, &row.label, &row.group) == nil {
			slots = append(slots, row)
		}
	}
	rows.Close()
	if len(slots) == 0 {
		return "", errAutomationUpstream
	}

	keptIDs := map[int]bool{}
	updated := 0
	parts := make([]string, 0, len(slots))
	if !forceCapture {
		for _, slot := range slots {
			acct := seoshope.AuditAcctFromPoolGroup(slot.group)
			if acct == 0 {
				continue
			}
			if s.tryKeepHealthyRecloudSlot(slot.id) {
				keptIDs[slot.id] = true
				updated++
				parts = append(parts, "aud"+strconv.Itoa(acct)+"=kept")
				log.Printf("[automation] seoshope siteaudit job %d slot #%d (%s) acct=%d cookie healthy — kept", job.ID, slot.id, slot.label, acct)
			}
		}
		if len(keptIDs) == len(slots) {
			return "kept " + strconv.Itoa(updated) + " seoshope siteaudit slot cookie(s) [" + strings.Join(parts, ", ") + "]", nil
		}
	}

	for _, slot := range slots {
		acct := seoshope.AuditAcctFromPoolGroup(slot.group)
		if acct == 0 || keptIDs[slot.id] {
			continue
		}
		tool, cerr := seoshope.CaptureAuditAcct(ctx, portal, acct)
		if cerr != nil {
			s.markRecloudPoolSlotDown(slot.id, "Seoshope Site Audit acct "+strconv.Itoa(acct)+" capture failed: "+automationPublicReason(cerr))
			parts = append(parts, "aud"+strconv.Itoa(acct)+"=fail")
			secrets = append(secrets, cookieValues(tool)...)
			log.Printf("[automation] seoshope siteaudit job %d slot #%d acct=%d capture failed: %v", job.ID, slot.id, acct, cerr)
			continue
		}
		raw, jerr := cookiesToJSON(tool)
		if jerr != nil || strings.TrimSpace(raw) == "" {
			s.markRecloudPoolSlotDown(slot.id, "Seoshope Site Audit acct "+strconv.Itoa(acct)+" empty cookie")
			parts = append(parts, "aud"+strconv.Itoa(acct)+"=empty")
			continue
		}
		// Prefer /siteaudit home for accesstool audit slots (toolkit uses /).
		ok, kind, reason := probeRecloudSlot(strings.TrimRight(seoshope.DefaultAuditUpstream(), "/")+"/siteaudit", raw, "")
		if !ok {
			ok, kind, reason = probeRecloudSlot(seoshope.DefaultAuditUpstream(), raw, "")
		}
		if !ok {
			if kind == "upstream_logged_out" {
				s.markRecloudPoolSlotCooldown(slot.id, "Seoshope Site Audit unlogged: "+reason)
			} else {
				s.markRecloudPoolSlotDown(slot.id, "Seoshope Site Audit probe failed: "+reason)
			}
			parts = append(parts, "aud"+strconv.Itoa(acct)+"=unlogged")
			secrets = append(secrets, raw)
			continue
		}
		secrets = append(secrets, raw)
		if s.writeRecloudPoolCookieForSlot(slot.id, raw) {
			updated++
			parts = append(parts, "aud"+strconv.Itoa(acct)+"=ok")
			log.Printf("[automation] seoshope siteaudit job %d slot #%d (%s) acct=%d updated", job.ID, slot.id, slot.label, acct)
		}
	}
	if updated == 0 {
		return "", errAutomationNoCookie
	}
	return "updated " + strconv.Itoa(updated) + " seoshope siteaudit slot(s) [" + strings.Join(parts, ", ") + "]", nil
}

// ensureNoxRecloudPoolJob seeds Nox credential/jobs for the Semrush recloud pool.
// One capture (1.semrush.com.in) updates the source; 2–4 pool_source from it (same proxy_token works cross-host).
func ensureNoxRecloudPoolJob(db *sql.DB) {
	if db == nil {
		return
	}
	wid := recloudPoolWebsiteID(db)
	if wid <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='noxtools' ORDER BY id LIMIT 1`).Scan(&credID) != nil || credID <= 0 {
		res, err := db.Exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at)
			VALUES (?,?,?,?,?,?)`, "NoxTools Main", "noxtools", "gebilalge73", "", now, now)
		if err != nil {
			log.Printf("[automation] nox recloud pool credential: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		credID = int(id)
		log.Printf("[automation] added NoxTools credential #%d", credID)
	}

	ensureNoxJob := func(name, kind string, targetWid int) int {
		var jobID int
		q := `SELECT id FROM automation_jobs WHERE credential_id=? AND COALESCE(job_kind,'tool')=?`
		args := []any{credID, kind}
		if kind == "tool" {
			q += ` AND target_website_id=?`
			args = append(args, targetWid)
		}
		q += ` ORDER BY id LIMIT 1`
		if db.QueryRow(q, args...).Scan(&jobID) == nil && jobID > 0 {
			_, _ = db.Exec(`UPDATE automation_jobs SET name=? WHERE id=?`, name, jobID)
			return jobID
		}
		interval := 20
		next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
		res, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,0,?,1,0,?,'','','',?,?,?)`,
			name, "noxtools", credID, targetWid, interval, next, now, now, kind)
		if err != nil {
			log.Printf("[automation] nox recloud pool job %s: %v", name, err)
			return 0
		}
		id, _ := res.LastInsertId()
		log.Printf("[automation] added job %s → website %d", name, targetWid)
		return int(id)
	}
	toolJobID := ensureNoxJob("Nox Semrush Pool", "tool", wid)
	if toolJobID <= 0 {
		return
	}
	ensureNoxRecloudPoolSlotsDB(db, toolJobID, wid)
}

func ensureNoxRecloudPoolSlotsDB(db *sql.DB, jobID, websiteID int) {
	if db == nil || jobID <= 0 || websiteID <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	var sourceID int
	_ = db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND pool_group=? LIMIT 1`, websiteID, noxRecloudPoolGroup).Scan(&sourceID)
	if sourceID <= 0 {
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots
			WHERE website_id=? AND lower(upstream_url) LIKE '%://1.semrush.com.in%'
			ORDER BY id ASC LIMIT 1`, websiteID).Scan(&sourceID)
	}
	if sourceID <= 0 {
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots
			WHERE website_id=? AND lower(upstream_url) LIKE '%.semrush.com.in%'
			  AND lower(upstream_url) NOT LIKE '%siteaudit%'
			ORDER BY id ASC LIMIT 1`, websiteID).Scan(&sourceID)
	}
	if sourceID <= 0 {
		res, err := db.Exec(`INSERT INTO recloud_pool_slots
			(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
			VALUES (?,?,?,'','',?,?,0,'healthy','',0,?,?)`,
			websiteID, noxRecloudPoolLabel, noxRecloudPoolUpstream, jobID, noxRecloudPoolGroup, now, now)
		if err != nil {
			log.Printf("[automation] nox recloud pool source slot: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		sourceID = int(id)
	} else {
		_, _ = db.Exec(`UPDATE recloud_pool_slots
			SET label=?, upstream_url=?, automation_job_id=?, pool_group=?, pool_source_id=0, last_checked_at=?
			WHERE id=?`, noxRecloudPoolLabel, noxRecloudPoolUpstream, jobID, noxRecloudPoolGroup, now, sourceID)
	}

	// Pool 2–4.semrush.com.in (and any other N.semrush.com.in except siteaudit) onto the source.
	rows, err := db.Query(`SELECT id, upstream_url, label FROM recloud_pool_slots
		WHERE website_id=? AND id<>? AND lower(upstream_url) LIKE '%.semrush.com.in%'
		  AND lower(upstream_url) NOT LIKE '%siteaudit%'
		ORDER BY id ASC`, websiteID, sourceID)
	if err != nil {
		return
	}
	type follower struct {
		id  int
		url string
		lab string
	}
	var followers []follower
	for rows.Next() {
		var f follower
		if rows.Scan(&f.id, &f.url, &f.lab) == nil {
			followers = append(followers, f)
		}
	}
	rows.Close()
	// Ensure Server 7–9 exist even on a fresh pool website.
	for _, f := range []struct {
		label string
		url   string
	}{
		{"Server 7", "https://2.semrush.com.in"},
		{"Server 8", "https://3.semrush.com.in"},
		{"Server 9", "https://4.semrush.com.in"},
	} {
		var fid int
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND lower(upstream_url)=? LIMIT 1`,
			websiteID, strings.ToLower(f.url)).Scan(&fid)
		if fid <= 0 {
			res, err := db.Exec(`INSERT INTO recloud_pool_slots
				(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
				VALUES (?,?,?,'','',0,'',?,'healthy','',0,?,?)`,
				websiteID, f.label, f.url, sourceID, now, now)
			if err == nil {
				id, _ := res.LastInsertId()
				followers = append(followers, follower{id: int(id), url: f.url, lab: f.label})
			}
		}
	}

	var sourceCookie string
	_ = db.QueryRow(`SELECT COALESCE(cookie,'') FROM recloud_pool_slots WHERE id=?`, sourceID).Scan(&sourceCookie)
	for _, f := range followers {
		lab := strings.TrimSpace(f.lab)
		if lab == "" {
			lab = f.url
		}
		if strings.TrimSpace(sourceCookie) != "" {
			_, _ = db.Exec(`UPDATE recloud_pool_slots
				SET cookie=?, automation_job_id=0, pool_group='', pool_source_id=?, status='healthy', last_error='', cooldown_until='', last_checked_at=?
				WHERE id=?`, sourceCookie, sourceID, now, f.id)
		} else {
			_, _ = db.Exec(`UPDATE recloud_pool_slots
				SET label=COALESCE(NULLIF(label,''),?), automation_job_id=0, pool_group='', pool_source_id=?, last_checked_at=?
				WHERE id=?`, lab, sourceID, now, f.id)
		}
	}
}

const markhorRecloudPoolGroup = "markhor_semrush"

// removeMarkhorFromRecloudPool deletes Markhor sm01/sm02 pool slots and disables
// the Markhor pool Home / Semrush Pool jobs so they cannot re-seed.
func removeMarkhorFromRecloudPool(db *sql.DB) {
	if db == nil {
		return
	}
	res, err := db.Exec(`DELETE FROM recloud_pool_slots
		WHERE LOWER(COALESCE(upstream_url,'')) LIKE '%markhorseotool.com%'
		   OR COALESCE(pool_group,'') = ?`, markhorRecloudPoolGroup)
	if err != nil {
		msg := strings.ToLower(err.Error())
		if !strings.Contains(msg, "no such table") && !strings.Contains(msg, "doesn't exist") {
			log.Printf("[automation] remove markhor pool slots: %v", err)
		}
	} else if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[automation] removed %d Markhor recloud pool slot(s)", n)
	}
	if automationRetireEnabled() {
		retireAutomationJobsByName(db, []string{"markhor home", "markhor semrush 1", "markhor semrush pool"})
	}
}

// ensureMarkhorRecloudPoolSlotsDB is a no-op — Markhor is no longer part of the pool.
func ensureMarkhorRecloudPoolSlotsDB(db *sql.DB, jobID, websiteID int) {
	_ = db
	_ = jobID
	_ = websiteID
}

// ensureAzadRecloudPoolLinks keeps xemrush Semrush slots cookie-shared from the Azad job source
// and tags the source with a stable pool_group so renumber/add/delete stay correct.
func ensureAzadRecloudPoolLinks(db *sql.DB) {
	if db == nil {
		return
	}
	wid := recloudPoolWebsiteID(db)
	if wid <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	const azadGroup = "azad_semrush"
	const azadUpstream = "https://semrush2.xemrush.site"
	const azadLabel = "Server 2"

	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='azad' ORDER BY id LIMIT 1`).Scan(&credID) != nil || credID <= 0 {
		res, err := db.Exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at)
			VALUES (?,?,?,?,?,?)`, "Azad Main", "azad", "", "", now, now)
		if err != nil {
			log.Printf("[automation] azad recloud pool credential: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		credID = int(id)
	}
	ensureAzadJob := func(name, kind string, targetWid int) int {
		var jobID int
		q := `SELECT id FROM automation_jobs WHERE credential_id=? AND COALESCE(job_kind,'tool')=?`
		args := []any{credID, kind}
		if kind == "tool" {
			q += ` AND target_website_id=?`
			args = append(args, targetWid)
		}
		q += ` ORDER BY id LIMIT 1`
		if db.QueryRow(q, args...).Scan(&jobID) == nil && jobID > 0 {
			_, _ = db.Exec(`UPDATE automation_jobs SET name=?, enabled=1, updated_at=? WHERE id=?`, name, now, jobID)
			return jobID
		}
		if kind == "tool" {
			if db.QueryRow(`SELECT id FROM automation_jobs WHERE provider='azad' AND COALESCE(job_kind,'tool')='tool' AND target_website_id=? ORDER BY id LIMIT 1`, targetWid).
				Scan(&jobID) == nil && jobID > 0 {
				_, _ = db.Exec(`UPDATE automation_jobs SET name=?, credential_id=?, enabled=1, updated_at=? WHERE id=?`, name, credID, now, jobID)
				return jobID
			}
		}
		interval := 20
		next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
		res, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,0,?,1,0,?,'','','',?,?,?)`,
			name, "azad", credID, targetWid, interval, next, now, now, kind)
		if err != nil {
			log.Printf("[automation] azad recloud pool job %s: %v", name, err)
			return 0
		}
		id, _ := res.LastInsertId()
		return int(id)
	}
	_ = ensureAzadJob("Azad Home", "session", 0)
	jobID := ensureAzadJob("Azad Semrush Pool", "tool", wid)
	if automationRetireEnabled() {
		retireAutomationJobsByName(db, []string{
			"azad grammarly", "azad jasper", "azad kwfinder", "azad leonardo",
			"azad quillbot", "azad rewritify", "azad semrush 2", "azad semrush 5", "azad semrush audit 1",
		})
	}
	if jobID <= 0 {
		return
	}

	var sourceID int
	_ = db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND pool_group=? LIMIT 1`, wid, azadGroup).Scan(&sourceID)
	if sourceID <= 0 {
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots
			WHERE website_id=? AND automation_job_id=?
			ORDER BY id ASC LIMIT 1`, wid, jobID).Scan(&sourceID)
	}
	if sourceID <= 0 {
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots
			WHERE website_id=? AND lower(upstream_url) LIKE '%xemrush.site%'
			ORDER BY id ASC LIMIT 1`, wid).Scan(&sourceID)
	}
	if sourceID <= 0 {
		res, err := db.Exec(`INSERT INTO recloud_pool_slots
			(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
			VALUES (?,?,?,'','',?,?,0,'healthy','',0,?,?)`,
			wid, azadLabel, azadUpstream, jobID, azadGroup, now, now)
		if err != nil {
			log.Printf("[automation] azad recloud pool source slot: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		sourceID = int(id)
	}
	_, _ = db.Exec(`UPDATE recloud_pool_slots
		SET label=?, upstream_url=?, automation_job_id=?, pool_group=?, pool_source_id=0, last_checked_at=?
		WHERE id=?`, azadLabel, azadUpstream, jobID, azadGroup, now, sourceID)
	for _, f := range []struct {
		label string
		url   string
	}{
		{"Server 3", "https://semrush3.xemrush.site"},
		{"Server 4", "https://semrush4.xemrush.site"},
	} {
		var fid int
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND (lower(upstream_url)=? OR label=?) LIMIT 1`,
			wid, strings.ToLower(f.url), f.label).Scan(&fid)
		if fid <= 0 {
			_, _ = db.Exec(`INSERT INTO recloud_pool_slots
				(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
				VALUES (?,?,?,'','',0,'',?,'healthy','',0,?,?)`,
				wid, f.label, f.url, sourceID, now, now)
		}
	}
	var sourceCookie string
	_ = db.QueryRow(`SELECT COALESCE(cookie,'') FROM recloud_pool_slots WHERE id=?`, sourceID).Scan(&sourceCookie)
	rows, err := db.Query(`SELECT id FROM recloud_pool_slots
		WHERE website_id=? AND id<>? AND lower(upstream_url) LIKE '%xemrush.site%'
		ORDER BY id ASC`, wid, sourceID)
	if err != nil {
		return
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	for _, id := range ids {
		if strings.TrimSpace(sourceCookie) != "" {
			_, _ = db.Exec(`UPDATE recloud_pool_slots
				SET cookie=?, automation_job_id=0, pool_group='', pool_source_id=?, status='healthy', last_error='', cooldown_until='', last_checked_at=?
				WHERE id=?`, sourceCookie, sourceID, now, id)
		} else {
			_, _ = db.Exec(`UPDATE recloud_pool_slots
				SET automation_job_id=0, pool_group='', pool_source_id=?, last_checked_at=?
				WHERE id=?`, sourceID, now, id)
		}
	}
}

// ensureMughalRecloudPoolSlots seeds manual Mughal Semrush hosts (no portal automation).
func ensureMughalRecloudPoolSlots(db *sql.DB, websiteID int) {
	if db == nil || websiteID <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, s := range []struct {
		label string
		url   string
	}{
		{"Server 1", "https://sm1.mughalseotools.xyz"},
		{"Server 5", "https://semx.mughalseotools.xyz"},
	} {
		var id int
		_ = db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND lower(upstream_url)=? LIMIT 1`,
			websiteID, strings.ToLower(s.url)).Scan(&id)
		if id > 0 {
			_, _ = db.Exec(`UPDATE recloud_pool_slots SET label=?, last_checked_at=? WHERE id=?`, s.label, now, id)
			continue
		}
		_, _ = db.Exec(`INSERT INTO recloud_pool_slots
			(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
			VALUES (?,?,?,'','',0,'',0,'healthy','',0,?,?)`,
			websiteID, s.label, s.url, now, now)
	}
}

// ensureSeoshopeRecloudPoolJob seeds Seoshope credential + Home/session + Semrush pool tool job.
// An existing Seoshope credential is left as the operator saved it.
func ensureSeoshopeRecloudPoolJob(db *sql.DB) {
	if db == nil {
		return
	}
	wid := recloudPoolWebsiteID(db)
	if wid <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	ensureMughalRecloudPoolSlots(db, wid)
	var credID int
	if db.QueryRow(`SELECT id FROM automation_credentials WHERE provider='seoshope' ORDER BY id LIMIT 1`).
		Scan(&credID) != nil || credID <= 0 {
		res, err := db.Exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at)
			VALUES (?,?,?,?,?,?)`, "Seoshope Main", "seoshope", "", "", now, now)
		if err != nil {
			log.Printf("[automation] seoshope recloud pool credential: %v", err)
			return
		}
		id, _ := res.LastInsertId()
		credID = int(id)
		log.Printf("[automation] added Seoshope credential #%d", credID)
	}

	ensureSeoshopeJob := func(name, kind string, targetWid int) int {
		var jobID int
		q := `SELECT id FROM automation_jobs WHERE credential_id=? AND COALESCE(job_kind,'tool')=?`
		args := []any{credID, kind}
		if kind == "tool" {
			q += ` AND target_website_id=?`
			args = append(args, targetWid)
		}
		q += ` ORDER BY id LIMIT 1`
		if db.QueryRow(q, args...).Scan(&jobID) == nil && jobID > 0 {
			_, _ = db.Exec(`UPDATE automation_jobs SET name=?, enabled=1, updated_at=? WHERE id=?`, name, now, jobID)
			return jobID
		}
		// Adopt legacy tool job that already points at the pool website.
		if kind == "tool" {
			if db.QueryRow(`SELECT id FROM automation_jobs WHERE provider='seoshope' AND COALESCE(job_kind,'tool')='tool' AND target_website_id=? ORDER BY id LIMIT 1`, targetWid).
				Scan(&jobID) == nil && jobID > 0 {
				_, _ = db.Exec(`UPDATE automation_jobs SET name=?, credential_id=?, enabled=1, updated_at=? WHERE id=?`, name, credID, now, jobID)
				return jobID
			}
		}
		interval := 20
		next := time.Now().UTC().Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
		res, err := db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,0,?,1,0,?,'','','',?,?,?)`,
			name, "seoshope", credID, targetWid, interval, next, now, now, kind)
		if err != nil {
			log.Printf("[automation] seoshope recloud pool job %s: %v", name, err)
			return 0
		}
		id, _ := res.LastInsertId()
		log.Printf("[automation] added job %s → website %d", name, targetWid)
		return int(id)
	}
	_ = ensureSeoshopeJob("Seoshope Home", "session", 0)
	toolJobID := ensureSeoshopeJob("Seoshope Semrush Pool", "tool", wid)
	if toolJobID <= 0 {
		return
	}
	(&server{db: db}).ensureSeoshopeRecloudSlots(automationJobRow{ID: toolJobID, TargetWebsiteID: wid})
}

// ensureSeoshopeRecloudSlots makes sure accts 1..6 exist as separate pool slots on the job website
// (Server 13 = acct 1 … Server 18 = acct 6), same upstream host, different sr_gate cookies later.
func (s *server) ensureSeoshopeRecloudSlots(job automationJobRow) {
	wid := job.TargetWebsiteID
	if wid <= 0 {
		return
	}
	upstream := seoshope.DefaultUpstream()
	now := time.Now().UTC().Format(time.RFC3339)
	for acct := 1; acct <= 6; acct++ {
		group := seoshope.PoolGroupForAcct(acct)
		label := "Server " + strconv.Itoa(12+acct) // 13..18
		var id int
		_ = s.db.QueryRow(`SELECT id FROM recloud_pool_slots WHERE website_id=? AND pool_group=? LIMIT 1`, wid, group).Scan(&id)
		if id > 0 {
			_, _ = s.db.Exec(`UPDATE recloud_pool_slots
				SET label=?, upstream_url=?, automation_job_id=?, pool_group=?, last_checked_at=?
				WHERE id=?`, label, upstream, job.ID, group, now, id)
			continue
		}
		// Reuse existing Server 13 / accesstool row for acct 1 when pool_group is still empty.
		if acct == 1 {
			_ = s.db.QueryRow(`SELECT id FROM recloud_pool_slots
				WHERE website_id=? AND LOWER(upstream_url) LIKE '%semnew.accesstool.in%'
				  AND (COALESCE(pool_group,'')='' OR pool_group=?)
				ORDER BY CASE WHEN label LIKE 'Server 13%' THEN 0 ELSE 1 END, id ASC LIMIT 1`, wid, group).Scan(&id)
			if id > 0 {
				_, _ = s.db.Exec(`UPDATE recloud_pool_slots
					SET label=?, upstream_url=?, automation_job_id=?, pool_group=?, last_checked_at=?
					WHERE id=?`, label, upstream, job.ID, group, now, id)
				continue
			}
		}
		_, _ = s.db.Exec(`INSERT INTO recloud_pool_slots
			(website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
			VALUES (?,?,?,'','',?, ?,0,'healthy','',0,?,?)`,
			wid, label, upstream, job.ID, group, now, now)
	}
}

func automationAccountBody(recipe automation.Recipe, cookies []cookieJSON) (string, error) {
	type documenter interface {
		Document(cookies []automation.Cookie) (string, error)
	}
	if doc, ok := recipe.(documenter); ok {
		return doc.Document(cookies)
	}
	return cookiesToJSON(cookies)
}

func (s *server) writeAhrefsCopies(job automationJobRow, target automationSite, raw, portal string) string {
	names := []string{}
	for _, id := range s.automationWakeIDs(job.ID) {
		if id == target.ID {
			continue
		}
		site, ok := s.loadAutomationSite(id)
		if !ok {
			continue
		}
		sameTool := target.ToolID > 0 && site.ToolID == target.ToolID
		if !sameTool && !automationHostMatches(upstreamHost(site.Upstream), portal) {
			continue
		}
		accountID := 0
		if site.Kind != "recloud" {
			accountID = s.firstAutomationAccount(site.ID)
			if accountID <= 0 {
				continue
			}
		}
		accountID, err := s.writeAutomationAccountCookie(site, accountID, raw)
		if err != nil {
			continue
		}
		s.shareCookieFrom(accountID)
		names = append(names, strings.TrimSpace(site.Name))
	}
	if len(names) == 0 {
		return ""
	}
	return "wrote cookie to " + strings.Join(names, ", ")
}

func upstreamHost(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return parsed.Hostname()
}

func (s *server) loginForAutomationJob(ctx context.Context, recipe automation.Recipe, job automationJobRow, username, password string, secrets []string) ([]cookieJSON, error) {
	// Prefer the dedicated homepage/session job when Storage is dead, same as Azad/AMZ:
	// that job refreshes Storage, then the tool job continues with the new cookie.
	if job.Kind != "session" && (job.Provider == "noxtools" || job.Provider == "rankytools" || job.Provider == "azad" || job.Provider == "seoshope" || job.Provider == amzRecloudPoolProvider || (job.Provider == "amztoolsconsultant" && !s.amzKeepaJob(job))) {
		log.Printf("[automation] job %d cookie expired, running the homepage job", job.ID)
		if err := s.runAmzHomepage(ctx, job.CredentialID); err != nil {
			if job.Provider == "amztoolsconsultant" || job.Provider == amzRecloudPoolProvider {
				return nil, err
			}
			// No homepage job yet — fall through to a direct Login into Storage.
			log.Printf("[automation] job %d homepage job unavailable; logging in directly", job.ID)
		} else {
			s.writeAutomationLog(job, "info", "homepage logged in", secrets)
			portal := s.readAutomationCookies(job.CredentialID)
			valid, updated, err := recipe.Check(ctx, portal)
			if err != nil {
				return nil, err
			}
			if !valid {
				return nil, errAutomationLoginPage
			}
			if len(updated) > 0 {
				portal = updated
			}
			return portal, nil
		}
	}
	log.Printf("[automation] job %d logging in", job.ID)
	return s.automationLogin(ctx, recipe, job, username, password, secrets)
}

func (s *server) amzKeepaJob(job automationJobRow) bool {
	site, ok := s.loadAutomationSite(job.TargetWebsiteID)
	if !ok {
		return false
	}
	return strings.Contains(strings.ToLower(site.Upstream), "browseanywhere.com")
}

func (s *server) runAmzHomepage(ctx context.Context, credentialID int) error {
	var id int
	var before string
	err := s.db.QueryRow(`SELECT id, COALESCE(last_run_at,'') FROM automation_jobs
		WHERE credential_id=? AND job_kind='session' AND enabled=1 ORDER BY id LIMIT 1`, credentialID).Scan(&id, &before)
	if err != nil || id <= 0 {
		return errAutomationHomepage
	}
	if _, err := s.db.Exec(`UPDATE automation_jobs SET run_requested=1 WHERE id=? AND running=0`, id); err != nil {
		return errAutomationHomepage
	}
	s.runAutomationJob(ctx, id)
	var after, result string
	if err := s.db.QueryRow(`SELECT COALESCE(last_run_at,''), COALESCE(last_result,'') FROM automation_jobs WHERE id=?`, id).Scan(&after, &result); err != nil {
		return errAutomationLoginPage
	}
	if after == before || result != "ok" {
		return errAutomationLoginPage
	}
	return nil
}

func (s *server) automationLogin(ctx context.Context, recipe automation.Recipe, job automationJobRow, username, password string, secrets []string) ([]cookieJSON, error) {
	cookies, err := recipe.Login(ctx, username, password)
	if err != nil {
		log.Printf("[automation] job %d login failed: %s", job.ID, scrubAutomation(err.Error(), secrets))
		return nil, err
	}
	if len(cookies) == 0 {
		return nil, errAutomationLoginPage
	}
	if err := s.saveAutomationCookies(job.CredentialID, cookies); err != nil {
		return nil, errAutomationLoginPage
	}
	s.writeAutomationLog(job, "info", "logged in", append(secrets, cookieValues(cookies)...))
	log.Printf("[automation] job %d logged in [%s]", job.ID, automation.Names(cookies))
	return cookies, nil
}

func automationKeptInterval(minutes int) int {
	if minutes == 0 {
		return 0
	}
	if minutes < 5 {
		return 5
	}
	if minutes > 1440 {
		return 1440
	}
	return minutes
}

func (s *server) automationRunInterval(job automationJobRow) int {
	current := job.IntervalMinutes
	_ = s.db.QueryRow(`SELECT interval_minutes FROM automation_jobs WHERE id=?`, job.ID).Scan(&current)
	return automationKeptInterval(current)
}

func automationNextRun(lastRun string, interval int, now time.Time) time.Time {
	if interval == 0 {
		return now
	}
	if interval < 5 {
		interval = 5
	}
	fromSave := now.Add(time.Duration(interval) * time.Minute)
	last, err := time.Parse(time.RFC3339, strings.TrimSpace(lastRun))
	if err != nil {
		return fromSave
	}
	fromLast := last.Add(time.Duration(interval) * time.Minute)
	if fromLast.Before(now) {
		return fromSave
	}
	return fromLast
}

func (s *server) claimAutomationJob(job automationJobRow) bool {
	now := time.Now().UTC()
	interval := automationKeptInterval(job.IntervalMinutes)
	next := now.Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
	var queued string
	var requested, running int
	if err := s.db.QueryRow(`SELECT queued_cause, run_requested, running FROM automation_jobs WHERE id=?`, job.ID).Scan(&queued, &requested, &running); err != nil || running == 1 {
		return false
	}
	cause := "schedule"
	if queued == "trigger" || queued == "manual" {
		cause = queued
	} else if requested == 1 {
		cause = "manual"
	}
	res, err := s.db.Exec(`UPDATE automation_jobs SET run_requested=0, queued_cause='', running=1, run_cause=?, next_run_at=?, updated_at=?
		WHERE id=? AND enabled=1 AND running=0 AND (run_requested=1 OR queued_cause<>'' OR (interval_minutes>0 AND next_run_at<=?) OR (interval_minutes>0 AND job_kind='session' AND TRIM(COALESCE(last_run_at,''))=''))`,
		cause, next, now.Format(time.RFC3339), job.ID, now.Format(time.RFC3339))
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n == 1
}

func (s *server) finishAutomation(job automationJobRow, result, reason string) {
	reason = scrubAutomation(reason, nil)
	if reason == "" {
		reason = "session still valid"
	}
	now := time.Now().UTC()
	interval := s.automationRunInterval(job)
	next := now.Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
	stamp := now.Format(time.RFC3339)
	triggerAt := automationTriggerStamp(s.db, job.ID, stamp)
	_, _ = s.db.Exec(`UPDATE automation_jobs SET last_run_at=?, last_result=?, last_reason=?, next_run_at=?, run_requested=0, running=0, run_cause='', wake_website_id=0, last_trigger_at=?, updated_at=? WHERE id=?`,
		stamp, result, reason, next, triggerAt, stamp, job.ID)
	log.Printf("[automation] job %d %s: %s", job.ID, result, reason)
}

func (s *server) failAutomation(job automationJobRow, err error, secrets []string) {
	reason := scrubAutomation(automationPublicReason(err), secrets)
	if reason == "" {
		reason = automationPublicReason(err)
	}
	s.writeAutomationLog(job, "error", reason, secrets)
	now := time.Now().UTC()
	interval := s.automationRunInterval(job)
	next := now.Add(time.Duration(interval) * time.Minute).Format(time.RFC3339)
	stamp := now.Format(time.RFC3339)
	triggerAt := automationTriggerStamp(s.db, job.ID, stamp)
	_, _ = s.db.Exec(`UPDATE automation_jobs SET last_run_at=?, last_result='failed', last_reason=?, next_run_at=?, run_requested=0, running=0, run_cause='', wake_website_id=0, last_trigger_at=?, updated_at=? WHERE id=?`,
		stamp, reason, next, triggerAt, stamp, job.ID)
	s.markRecloudPoolSlotsFailedForJob(job, err, reason)
	log.Printf("[automation] job %d failed: %s", job.ID, reason)
}

func (s *server) writeAutomationLog(job automationJobRow, level, message string, secrets []string) {
	message = scrubAutomation(message, secrets)
	if message == "" {
		if level == "error" {
			message = errAutomationLoginPage.Error()
		} else {
			message = "session still valid"
		}
	}
	if level != "info" && level != "error" {
		level = "info"
	}
	_, _ = s.db.Exec(`INSERT INTO automation_logs (job_id, job_name, credential_id, credential_name, level, message, created_at)
		VALUES (?,?,?,?,?,?,?)`,
		job.ID, job.Name, job.CredentialID, job.CredentialName, level, message, time.Now().UTC().Format(time.RFC3339))
}

func (s *server) loadAutomationJob(id int) (automationJobRow, bool) {
	var job automationJobRow
	err := s.db.QueryRow(`SELECT j.id, j.name, j.provider, j.credential_id, COALESCE(c.name, ''),
		j.target_website_id, j.target_account_id, j.interval_minutes, j.enabled, COALESCE(j.job_kind, 'tool')
		FROM automation_jobs j LEFT JOIN automation_credentials c ON c.id=j.credential_id
		WHERE j.id=?`, id).Scan(&job.ID, &job.Name, &job.Provider, &job.CredentialID, &job.CredentialName,
		&job.TargetWebsiteID, &job.TargetAccountID, &job.IntervalMinutes, &job.Enabled, &job.Kind)
	return job, err == nil
}

func (s *server) loadAutomationSite(id int) (automationSite, bool) {
	var site automationSite
	err := s.db.QueryRow(`SELECT id, tool_id, name, domain, COALESCE(kind, ''), COALESCE(upstream_url, '') FROM websites WHERE id=?`, id).
		Scan(&site.ID, &site.ToolID, &site.Name, &site.Domain, &site.Kind, &site.Upstream)
	return site, err == nil
}

func (s *server) firstAutomationAccount(websiteID int) int {
	var id int
	if err := s.db.QueryRow(`SELECT id FROM accounts WHERE website_id=? ORDER BY id ASC LIMIT 1`, websiteID).Scan(&id); err != nil {
		return 0
	}
	return id
}

func (s *server) readAccountUserAgent(accountID int) string {
	if accountID <= 0 {
		return ""
	}
	var ua string
	err := s.db.QueryRow(`SELECT CASE WHEN TRIM(COALESCE(a.user_agent, '')) != '' THEN a.user_agent ELSE COALESCE(ua.user_agent, '') END
		FROM accounts a LEFT JOIN user_agents ua ON ua.id=a.user_agent_id WHERE a.id=?`, accountID).Scan(&ua)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(ua)
}

func cookieNamed(cookies []cookieJSON, name string) bool {
	for _, cookie := range cookies {
		if strings.EqualFold(cookie.Name, name) && strings.TrimSpace(cookie.Value) != "" {
			return true
		}
	}
	return false
}

func cookieHasChatGPTSession(cookies []cookieJSON) bool {
	for _, cookie := range cookies {
		name := strings.TrimSpace(cookie.Name)
		if name == "__Secure-next-auth.session-token" || strings.HasPrefix(name, "__Secure-next-auth.session-token.") {
			if strings.TrimSpace(cookie.Value) != "" {
				return true
			}
		}
	}
	return false
}

func (s *server) readAccountCookies(accountID int) []cookieJSON {
	if accountID <= 0 {
		return nil
	}
	var raw string
	if err := s.db.QueryRow(`SELECT COALESCE(cookie, '') FROM accounts WHERE id=?`, accountID).Scan(&raw); err != nil {
		return nil
	}
	return parseStoredCookies(raw)
}

func (s *server) readAutomationCookies(credentialID int) []cookieJSON {
	var raw string
	if err := s.db.QueryRow(`SELECT cookies_json FROM automation_storage WHERE credential_id=?`, credentialID).Scan(&raw); err != nil {
		return nil
	}
	return parseStoredCookies(raw)
}

func (s *server) saveAutomationCookies(credentialID int, cookies []cookieJSON) error {
	raw, err := cookiesToJSON(cookies)
	if err != nil {
		return err
	}
	return s.replaceAutomationStorage(credentialID, raw)
}

func (s *server) replaceAutomationStorage(credentialID int, raw string) error {
	var ua string
	_ = s.db.QueryRow(`SELECT COALESCE(user_agent, '') FROM automation_storage WHERE credential_id=?`, credentialID).Scan(&ua)
	return s.writeAutomationStorage(credentialID, raw, ua)
}

func (s *server) writeAutomationStorage(credentialID int, raw, userAgent string) error {
	raw = strings.TrimSpace(raw)
	userAgent = strings.TrimSpace(userAgent)
	if raw == "" {
		return errAutomationLoginPage
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM automation_storage WHERE credential_id=?`, credentialID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO automation_storage (credential_id, cookies_json, updated_at, user_agent) VALUES (?,?,?,?)`,
		credentialID, raw, time.Now().UTC().Format(time.RFC3339), userAgent); err != nil {
		return err
	}
	return tx.Commit()
}

// amzDiamondProbe verifies Helium Diamond opens before stamping shared tool cookies.
// Overridable in tests so unit suites do not hit the live portal.
var amzDiamondProbe = amz.ProbeDiamond

func (s *server) writeAmzDiamondCookie(portal []cookieJSON) (string, error) {
	cookies := amz.HomepageCookies(portal)
	if err := amzDiamondProbe(context.Background(), cookies); err != nil {
		return "", err
	}
	raw, err := cookiesToJSON(cookies)
	if err != nil {
		return "", err
	}
	// All shared AmzToolsConsultant recloud rows (not Keepa/browseanywhere).
	rows, err := s.db.Query(`SELECT id FROM websites WHERE kind='recloud'
		AND lower(upstream_url) LIKE '%amztoolsconsultant.com%'
		AND lower(upstream_url) NOT LIKE '%browseanywhere%'
		AND lower(upstream_url) NOT LIKE '%kp01%'`)
	if err != nil {
		return "", err
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	var wrote []string
	for _, id := range ids {
		site, ok := s.loadAutomationSite(id)
		if !ok {
			continue
		}
		accountID, err := s.writeAutomationAccountCookie(site, 0, raw)
		if err != nil {
			return "", err
		}
		s.shareCookieFrom(accountID)
		wrote = append(wrote, strings.TrimSpace(site.Name))
	}
	// Semrush pool (sr02) uses provider amz_sr02 — never write pool slots from ATC Home/Shared.
	if len(wrote) == 0 {
		return "", nil
	}
	return "wrote homepage cookie to " + strings.Join(wrote, ", "), nil
}

func (s *server) writeAmzRecloudPoolHomepage(rawCookie string) int {
	rawCookie = strings.TrimSpace(rawCookie)
	if rawCookie == "" {
		return 0
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`UPDATE recloud_pool_slots
		SET cookie=?, status='healthy', cooldown_until='', last_error='', last_checked_at=?
		WHERE pool_group LIKE 'amz_%'`, rawCookie, now)
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		log.Printf("[recloud-pool] amz homepage session updated %d pool slot(s) -> healthy", n)
	}
	return int(n)
}

func (s *server) writeAutomationAccountCookie(site automationSite, accountID int, cookie string) (int, error) {
	cookie = strings.TrimSpace(cookie)
	if cookie == "" {
		return 0, errAutomationLoginPage
	}
	if site.Kind == "recloud" {
		return s.saveRecloudCookie(site.ID, cookie)
	}
	if accountID <= 0 {
		return 0, errAutomationLoginPage
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`UPDATE accounts SET cookie=?, status='active', cookie_updated_at=?, failure_count=0 WHERE id=? AND website_id=?`,
		cookie, now, accountID, site.ID)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return 0, errAutomationLoginPage
	}
	return accountID, nil
}

func (s *server) automationProviders() []any {
	recipeMu.Lock()
	defer recipeMu.Unlock()
	ids := make([]string, 0, len(automationRecipes))
	for id := range automationRecipes {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	items := []any{}
	for _, id := range ids {
		label := automationProviderNames[id]
		if label == "" {
			label = id
		}
		items = append(items, map[string]any{"id": id, "label": label})
	}
	return items
}

func (s *server) listAutomationCredentials(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	page, size, q := pageQuery(r)
	where := "1=1"
	args := []any{}
	if q != "" {
		where += " AND (name LIKE ? OR provider LIKE ? OR username LIKE ?)"
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM automation_credentials WHERE `+where, args...).Scan(&total); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	page = clampPage(page, size, total)
	qargs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := s.db.Query(`SELECT id, name, provider, username, updated_at, CASE WHEN TRIM(password_enc)='' THEN 0 ELSE 1 END, CASE WHEN TRIM(COALESCE(totp_enc,''))='' THEN 0 ELSE 1 END
		FROM automation_credentials WHERE `+where+` ORDER BY name LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, has, hasTOTP int
		var name, provider, username, updated string
		if rows.Scan(&id, &name, &provider, &username, &updated, &has, &hasTOTP) != nil {
			continue
		}
		items = append(items, map[string]any{
			"id": id, "name": name, "provider": provider, "username": username,
			"has_password": has == 1, "has_totp": hasTOTP == 1, "updated_at": updated,
		})
	}
	s.writePage(w, page, size, total, items)
}

func (s *server) saveAutomationCredential(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	var body struct {
		ID        int    `json:"id"`
		Name      string `json:"name"`
		Provider  string `json:"provider"`
		Username  string `json:"username"`
		Password  string `json:"password"`
		TOTPKey   string `json:"totp_key"`
		ClearTOTP bool   `json:"clear_totp"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Provider = strings.TrimSpace(body.Provider)
	body.Username = strings.TrimSpace(body.Username)
	if body.Name == "" {
		writeErr(w, 400, "Enter a name")
		return
	}
	if !knownAutomationProvider(body.Provider) {
		writeErr(w, 400, "Choose a provider")
		return
	}
	if body.Username == "" {
		writeErr(w, 400, "Enter a username")
		return
	}
	totpEnc, totpSet := "", false
	if strings.TrimSpace(body.TOTPKey) != "" {
		if _, err := automation.TOTP(body.TOTPKey, time.Now()); err != nil {
			writeErr(w, 400, "The 2FA key is not valid. Paste the Base32 key or the otpauth:// link.")
			return
		}
		enc, err := encryptAutomation(automation.CleanTOTPSecret(body.TOTPKey))
		if err != nil {
			writeErr(w, 500, "Could not save the 2FA key")
			return
		}
		totpEnc, totpSet = enc, true
	} else if body.ClearTOTP {
		totpSet = true
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if body.ID == 0 {
		enc := ""
		if strings.TrimSpace(body.Password) == "" {
			if body.Provider != "ahrefs" && body.Provider != "chatgpt" && body.Provider != "sellthetrend" {
				writeErr(w, 400, "Enter a password")
				return
			}
		} else {
			var err error
			enc, err = encryptAutomation(body.Password)
			if err != nil {
				writeErr(w, 500, "Could not save the password")
				return
			}
		}
		res, err := s.db.Exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at) VALUES (?,?,?,?,?,?)`,
			body.Name, body.Provider, body.Username, enc, now, now)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		if newID, _ := res.LastInsertId(); newID > 0 && totpSet {
			_, _ = s.db.Exec(`UPDATE automation_credentials SET totp_enc=? WHERE id=?`, totpEnc, newID)
		}
		writeJSON(w, 200, map[string]string{"status": "ok"})
		return
	}
	var exists int
	if err := s.db.QueryRow(`SELECT id FROM automation_credentials WHERE id=?`, body.ID).Scan(&exists); err != nil {
		writeErr(w, 404, "Credential not found")
		return
	}
	if strings.TrimSpace(body.Password) == "" {
		_, err := s.db.Exec(`UPDATE automation_credentials SET name=?, provider=?, username=?, updated_at=? WHERE id=?`,
			body.Name, body.Provider, body.Username, now, body.ID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	} else {
		enc, err := encryptAutomation(body.Password)
		if err != nil {
			writeErr(w, 500, "Could not save the password")
			return
		}
		_, err = s.db.Exec(`UPDATE automation_credentials SET name=?, provider=?, username=?, password_enc=?, updated_at=? WHERE id=?`,
			body.Name, body.Provider, body.Username, enc, now, body.ID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
	}
	if totpSet {
		_, _ = s.db.Exec(`UPDATE automation_credentials SET totp_enc=? WHERE id=?`, totpEnc, body.ID)
	}
	// Fresh credential updated -> clear stale portal cookies and re-enable any blocked recloud pool slots linked to this credential
	_, _ = s.db.Exec(`DELETE FROM automation_storage WHERE credential_id=?`, body.ID)
	_, _ = s.db.Exec(`UPDATE recloud_pool_slots SET status='healthy', last_error='', cooldown_until=''
		WHERE status='down' AND automation_job_id IN (SELECT id FROM automation_jobs WHERE credential_id=?)`, body.ID)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) deleteAutomationCredential(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	id, _ := strconv.Atoi(r.URL.Query().Get("id"))
	if id <= 0 {
		writeErr(w, 400, "Choose a credential")
		return
	}
	rows, err := s.db.Query(`SELECT name FROM automation_jobs WHERE credential_id=? ORDER BY name`, id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	var names []string
	for rows.Next() {
		var name string
		if rows.Scan(&name) == nil && strings.TrimSpace(name) != "" {
			names = append(names, name)
		}
	}
	rows.Close()
	if len(names) > 0 {
		writeErr(w, 400, "Jobs still use this credential: "+strings.Join(names, ", "))
		return
	}
	_, _ = s.db.Exec(`DELETE FROM automation_storage WHERE credential_id=?`, id)
	_, _ = s.db.Exec(`DELETE FROM automation_credentials WHERE id=?`, id)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) listAutomationStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	page, size, q := pageQuery(r)
	where := "1=1"
	args := []any{}
	if q != "" {
		where += " AND (c.name LIKE ? OR c.provider LIKE ? OR c.username LIKE ?)"
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM automation_credentials c WHERE `+where, args...).Scan(&total); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	page = clampPage(page, size, total)
	qargs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := s.db.Query(`SELECT c.id, c.name, c.provider, COALESCE(st.updated_at, ''),
		(SELECT COUNT(*) FROM automation_jobs j WHERE j.credential_id=c.id)
		FROM automation_credentials c
		LEFT JOIN automation_storage st ON st.credential_id=c.id
		WHERE `+where+` ORDER BY c.name LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, jobs int
		var name, provider, updated string
		if rows.Scan(&id, &name, &provider, &updated, &jobs) != nil {
			continue
		}
		items = append(items, map[string]any{
			"credential_id": id, "name": name, "provider": provider, "updated_at": updated, "job_count": jobs,
		})
	}
	s.writePage(w, page, size, total, items)
}

func (s *server) getAutomationStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	id, _ := strconv.Atoi(r.PathValue("credentialId"))
	if id <= 0 {
		writeErr(w, 400, "Choose a credential")
		return
	}
	var exists int
	if err := s.db.QueryRow(`SELECT id FROM automation_credentials WHERE id=?`, id).Scan(&exists); err != nil {
		writeErr(w, 404, "Credential not found")
		return
	}
	var cookie, updated, userAgent, provider string
	_ = s.db.QueryRow(`SELECT COALESCE(provider, '') FROM automation_credentials WHERE id=?`, id).Scan(&provider)
	_ = s.db.QueryRow(`SELECT cookies_json, updated_at, COALESCE(user_agent, '') FROM automation_storage WHERE credential_id=?`, id).Scan(&cookie, &updated, &userAgent)
	writeJSON(w, 200, map[string]any{"credential_id": id, "provider": provider, "cookie": cookie, "user_agent": userAgent, "updated_at": updated})
}

func (s *server) saveAutomationStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	var body struct {
		CredentialID int    `json:"credential_id"`
		Cookie       string `json:"cookie"`
		UserAgent    string `json:"user_agent"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	if body.CredentialID <= 0 {
		writeErr(w, 400, "Choose a credential")
		return
	}
	var exists int
	if err := s.db.QueryRow(`SELECT id FROM automation_credentials WHERE id=?`, body.CredentialID).Scan(&exists); err != nil {
		writeErr(w, 404, "Credential not found")
		return
	}
	if strings.TrimSpace(body.Cookie) == "" {
		writeErr(w, 400, "Enter a cookie")
		return
	}
	if err := s.writeAutomationStorage(body.CredentialID, body.Cookie, strings.TrimSpace(body.UserAgent)); err != nil {
		writeErr(w, 500, "Could not save the cookie")
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) listAutomationJobs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	page, size, q := pageQuery(r)
	where := "1=1"
	args := []any{}
	if q != "" {
		where += " AND (j.name LIKE ? OR c.name LIKE ? OR w.name LIKE ? OR w.domain LIKE ?)"
		like := "%" + q + "%"
		args = append(args, like, like, like, like)
	}
	from := ` FROM automation_jobs j
		LEFT JOIN automation_credentials c ON c.id=j.credential_id
		LEFT JOIN websites w ON w.id=j.target_website_id
		LEFT JOIN accounts a ON a.id=j.target_account_id
		WHERE `
	// tab counts follow the search box, not the selected tab
	var enabledCount, disabledCount int
	if err := s.db.QueryRow(`SELECT COALESCE(SUM(CASE WHEN j.enabled=1 THEN 1 ELSE 0 END),0), COALESCE(SUM(CASE WHEN j.enabled=1 THEN 0 ELSE 1 END),0) `+from+where, args...).Scan(&enabledCount, &disabledCount); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	switch r.URL.Query().Get("state") {
	case "enabled":
		where += " AND j.enabled=1"
	case "disabled":
		where += " AND COALESCE(j.enabled,0)<>1"
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) `+from+where, args...).Scan(&total); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	page = clampPage(page, size, total)
	qargs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := s.db.Query(`SELECT j.id, j.name, j.provider, j.credential_id, COALESCE(c.name, ''),
		j.target_website_id, COALESCE(w.name, ''), COALESCE(w.domain, ''), j.target_account_id, COALESCE(a.name, ''),
		j.interval_minutes, j.enabled, COALESCE(j.job_kind, 'tool'), COALESCE(j.running, 0), j.last_run_at, j.last_result, j.last_reason, j.next_run_at `+from+where+
		` ORDER BY j.name LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, credID, websiteID, accountID, interval, enabled, runningFlag int
		var name, provider, credName, siteName, domain, accountName, kind, lastRun, lastResult, lastReason, nextRun string
		if rows.Scan(&id, &name, &provider, &credID, &credName, &websiteID, &siteName, &domain, &accountID, &accountName,
			&interval, &enabled, &kind, &runningFlag, &lastRun, &lastResult, &lastReason, &nextRun) != nil {
			continue
		}
		if kind != "session" {
			kind = "tool"
		}
		label := websiteChoiceLabel(siteName, domain)
		if kind == "session" {
			label = "Homepage"
		}
		items = append(items, map[string]any{
			"id": id, "name": name, "provider": provider,
			"credential_id": credID, "credential_name": credName,
			"target_website_id": websiteID, "target_label": label,
			"job_kind":          kind,
			"target_account_id": accountID, "target_account_name": accountName,
			"interval_minutes": interval, "enabled": enabled == 1,
			"running":     runningFlag == 1,
			"last_run_at": lastRun, "last_result": lastResult, "last_reason": lastReason, "next_run_at": nextRun,
		})
	}
	// close the list before the per-job lookup: a single-connection database would wait on itself
	rows.Close()
	for _, item := range items {
		job := item.(map[string]any)
		job["wake_website_ids"] = s.automationWakeIDs(job["id"].(int))
	}
	if items == nil {
		items = []any{}
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "pageSize": size,
		"enabled_count": enabledCount, "disabled_count": disabledCount})
}

func (s *server) saveAutomationJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	var body struct {
		ID              int    `json:"id"`
		Name            string `json:"name"`
		Provider        string `json:"provider"`
		CredentialID    int    `json:"credential_id"`
		TargetWebsiteID int    `json:"target_website_id"`
		TargetAccountID int    `json:"target_account_id"`
		IntervalMinutes int    `json:"interval_minutes"`
		Enabled         bool   `json:"enabled"`
		WakeWebsiteIDs  []int  `json:"wake_website_ids"`
		JobKind         string `json:"job_kind"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	body.Name = strings.TrimSpace(body.Name)
	body.Provider = strings.TrimSpace(body.Provider)
	if body.Name == "" {
		writeErr(w, 400, "Enter a name")
		return
	}
	if !knownAutomationProvider(body.Provider) {
		writeErr(w, 400, "Choose a provider")
		return
	}
	if body.IntervalMinutes != 0 && (body.IntervalMinutes < 5 || body.IntervalMinutes > 1440) {
		writeErr(w, 400, "Use 0 to turn the timer off, or 5 to 1440 minutes")
		return
	}
	makeCredential := cookieOnlyProvider(body.Provider) && body.CredentialID <= 0
	if !makeCredential {
		var credProvider string
		if err := s.db.QueryRow(`SELECT provider FROM automation_credentials WHERE id=?`, body.CredentialID).Scan(&credProvider); err != nil {
			writeErr(w, 400, "Choose a credential")
			return
		}
		if credProvider != body.Provider {
			writeErr(w, 400, "Credential provider does not match the job")
			return
		}
	}
	body.JobKind = strings.TrimSpace(body.JobKind)
	if body.JobKind != "session" {
		body.JobKind = "tool"
	}
	if body.JobKind == "session" && (body.Provider == "ahrefs" || body.Provider == "chatgpt" || body.Provider == "zikaanalytics" || body.Provider == "erank" || body.Provider == "sellthetrend") {
		writeErr(w, 400, "This provider only updates a tool")
		return
	}
	var site automationSite
	if body.JobKind == "session" {
		body.TargetWebsiteID = 0
		body.TargetAccountID = 0
		body.WakeWebsiteIDs = nil
	} else {
		var siteOK bool
		site, siteOK = s.loadAutomationSite(body.TargetWebsiteID)
		if !siteOK {
			writeErr(w, 400, "Choose a website")
			return
		}
	}
	if body.JobKind == "session" || site.Kind == "recloud" || site.Kind == "recloud_pool" {
		body.TargetAccountID = 0
	} else if !cookieOnlyProvider(body.Provider) || body.TargetAccountID > 0 {
		var accountWebsite int
		if err := s.db.QueryRow(`SELECT website_id FROM accounts WHERE id=?`, body.TargetAccountID).Scan(&accountWebsite); err != nil || accountWebsite != site.ID {
			writeErr(w, 400, "Choose an account")
			return
		}
	}
	enabled := 0
	if body.Enabled {
		enabled = 1
	}
	if cookieOnlyProvider(body.Provider) {
		// Two jobs on one account would overwrite each other's renewed cookie. Account 0 is "automatic", one per website.
		var other string
		if s.db.QueryRow(`SELECT name FROM automation_jobs WHERE provider=? AND target_website_id=? AND target_account_id=? AND id<>? LIMIT 1`,
			body.Provider, body.TargetWebsiteID, body.TargetAccountID, body.ID).Scan(&other) == nil {
			writeErr(w, 400, "This account already has a job: "+other)
			return
		}
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339)
	if makeCredential {
		id, err := s.createCookieOnlyCredential(body.Name, body.Provider, stamp)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		body.CredentialID = id
	}
	if body.ID == 0 {
		next := now.Add(time.Duration(body.IntervalMinutes) * time.Minute).Format(time.RFC3339)
		if body.JobKind == "session" {
			next = stamp
		}
		res, err := s.db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,?,?,?,?,?,0,?,'','','',?,?,?)`,
			body.Name, body.Provider, body.CredentialID, body.TargetWebsiteID, body.TargetAccountID, body.IntervalMinutes, enabled, next, stamp, stamp, body.JobKind)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		newID, _ := res.LastInsertId()
		s.saveAutomationWakeSites(int(newID), body.TargetWebsiteID, body.WakeWebsiteIDs)
		writeJSON(w, 200, map[string]string{"status": "ok"})
		return
	}
	var prevInterval int
	var prevNext, lastRun string
	if err := s.db.QueryRow(`SELECT interval_minutes, next_run_at, last_run_at FROM automation_jobs WHERE id=?`, body.ID).Scan(&prevInterval, &prevNext, &lastRun); err != nil {
		writeErr(w, 404, "Job not found")
		return
	}
	next := prevNext
	if prevInterval != body.IntervalMinutes {
		next = automationNextRun(lastRun, body.IntervalMinutes, now).Format(time.RFC3339)
	}
	if _, err := s.db.Exec(`UPDATE automation_jobs SET name=?, provider=?, credential_id=?, target_website_id=?, target_account_id=?, interval_minutes=?, enabled=?, next_run_at=?, updated_at=?, job_kind=? WHERE id=?`,
		body.Name, body.Provider, body.CredentialID, body.TargetWebsiteID, body.TargetAccountID, body.IntervalMinutes, enabled, next, stamp, body.JobKind, body.ID); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	s.saveAutomationWakeSites(body.ID, body.TargetWebsiteID, body.WakeWebsiteIDs)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) bulkAutomationJobs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	var body struct {
		IDs             []int `json:"ids"`
		Enabled         *bool `json:"enabled"`
		IntervalMinutes *int  `json:"interval_minutes"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	if len(body.IDs) == 0 {
		writeErr(w, 400, "Select at least one job")
		return
	}
	if len(body.IDs) > 200 {
		writeErr(w, 400, "Select at most 200 jobs")
		return
	}
	if body.Enabled == nil && body.IntervalMinutes == nil {
		writeErr(w, 400, "Choose enable, disable, or an interval")
		return
	}
	if body.IntervalMinutes != nil {
		n := *body.IntervalMinutes
		if n != 0 && (n < 5 || n > 1440) {
			writeErr(w, 400, "Use 0 to turn the timer off, or 5 to 1440 minutes")
			return
		}
	}
	now := time.Now().UTC()
	stamp := now.Format(time.RFC3339)
	updated := 0
	seen := map[int]bool{}
	for _, id := range body.IDs {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		var lastRun string
		var prevInterval int
		if err := s.db.QueryRow(`SELECT interval_minutes, last_run_at FROM automation_jobs WHERE id=?`, id).Scan(&prevInterval, &lastRun); err != nil {
			continue
		}
		sets := []string{"updated_at=?"}
		args := []any{stamp}
		if body.Enabled != nil {
			enabled := 0
			if *body.Enabled {
				enabled = 1
			}
			sets = append(sets, "enabled=?")
			args = append(args, enabled)
		}
		if body.IntervalMinutes != nil {
			sets = append(sets, "interval_minutes=?", "next_run_at=?")
			args = append(args, *body.IntervalMinutes, automationNextRun(lastRun, *body.IntervalMinutes, now).Format(time.RFC3339))
		}
		args = append(args, id)
		if _, err := s.db.Exec(`UPDATE automation_jobs SET `+strings.Join(sets, ", ")+` WHERE id=?`, args...); err != nil {
			continue
		}
		updated++
	}
	if updated == 0 {
		writeErr(w, 400, "No jobs were updated")
		return
	}
	writeJSON(w, 200, map[string]any{"status": "ok", "updated": updated})
}

func (s *server) deleteAutomationJob(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	id, _ := strconv.Atoi(r.URL.Query().Get("id"))
	if id <= 0 {
		writeErr(w, 400, "Choose a job")
		return
	}
	var credentialID int
	_ = s.db.QueryRow(`SELECT credential_id FROM automation_jobs WHERE id=?`, id).Scan(&credentialID)
	_, _ = s.db.Exec(`DELETE FROM automation_job_sites WHERE job_id=?`, id)
	_, _ = s.db.Exec(`DELETE FROM automation_jobs WHERE id=?`, id)
	s.dropCookieOnlyCredential(credentialID)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) runAutomationJobNow(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	id, _ := strconv.Atoi(r.PathValue("id"))
	var enabled int
	if err := s.db.QueryRow(`SELECT enabled FROM automation_jobs WHERE id=?`, id).Scan(&enabled); err != nil {
		writeErr(w, 404, "Job not found")
		return
	}
	if enabled != 1 {
		writeErr(w, 400, "Enable the job first")
		return
	}
	// Manual Run now must unblock a stuck running=1 from a prior crash/hang.
	if _, err := s.db.Exec(`UPDATE automation_jobs SET running=0, run_cause='', run_requested=1, updated_at=? WHERE id=?`,
		time.Now().UTC().Format(time.RFC3339), id); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	go s.runDueAutomationJobs()
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

// unstickAutomationJobs clears every stuck running=1 flag (crash leftover) so jobs can run again.
func (s *server) unstickAutomationJobs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`UPDATE automation_jobs SET running=0, run_cause='', updated_at=? WHERE running=1`, now)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	n, _ := res.RowsAffected()
	log.Printf("[automation] unstick button cleared %d stuck running job(s)", n)
	writeJSON(w, 200, map[string]any{"status": "ok", "cleared": n})
}

func (s *server) listAutomationLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	page, size, q := pageQuery(r)
	where := "1=1"
	args := []any{}
	if q != "" {
		where += " AND (message LIKE ? OR job_name LIKE ? OR credential_name LIKE ?)"
		like := "%" + q + "%"
		args = append(args, like, like, like)
	}
	if jobID, _ := strconv.Atoi(r.URL.Query().Get("jobId")); jobID > 0 {
		where += " AND job_id=?"
		args = append(args, jobID)
	}
	level := strings.TrimSpace(r.URL.Query().Get("level"))
	if level == "info" || level == "error" {
		where += " AND level=?"
		args = append(args, level)
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM automation_logs WHERE `+where, args...).Scan(&total); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	page = clampPage(page, size, total)
	qargs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := s.db.Query(`SELECT id, created_at, job_id, job_name, credential_id, credential_name, level, message
		FROM automation_logs WHERE `+where+` ORDER BY created_at DESC, id DESC LIMIT ? OFFSET ?`, qargs...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var id, jobID, credID int
		var created, jobName, credName, level, message string
		if rows.Scan(&id, &created, &jobID, &jobName, &credID, &credName, &level, &message) != nil {
			continue
		}
		items = append(items, map[string]any{
			"id": id, "created_at": created, "job_id": jobID, "job_name": jobName,
			"credential_id": credID, "credential_name": credName, "level": level, "message": message,
		})
	}
	s.writePage(w, page, size, total, items)
}

func (s *server) clearAutomationLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	if _, err := s.db.Exec(`DELETE FROM automation_logs`); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) automationOptions(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	s.ensureAutomationTables()
	credRows, err := s.db.Query(`SELECT id, name, provider, username FROM automation_credentials ORDER BY name`)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	credentials := []any{}
	for credRows.Next() {
		var id int
		var name, provider, username string
		if credRows.Scan(&id, &name, &provider, &username) != nil {
			continue
		}
		credentials = append(credentials, map[string]any{"id": id, "name": name, "provider": provider, "username": username})
	}
	credRows.Close()
	jobRows, err := s.db.Query(`SELECT id, name FROM automation_jobs ORDER BY name`)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	jobs := []any{}
	for jobRows.Next() {
		var id int
		var name string
		if jobRows.Scan(&id, &name) != nil {
			continue
		}
		jobs = append(jobs, map[string]any{"id": id, "name": name})
	}
	jobRows.Close()
	siteRows, err := s.db.Query(`SELECT id, tool_id, name, domain, COALESCE(kind, '') FROM websites ORDER BY name`)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	type siteAccounts struct {
		ID       int
		ToolID   int
		Name     string
		Domain   string
		Kind     string
		Accounts []any
	}
	sites := map[int]*siteAccounts{}
	var siteOrder []int
	for siteRows.Next() {
		item := &siteAccounts{Accounts: []any{}}
		if siteRows.Scan(&item.ID, &item.ToolID, &item.Name, &item.Domain, &item.Kind) != nil {
			continue
		}
		sites[item.ID] = item
		siteOrder = append(siteOrder, item.ID)
	}
	siteRows.Close()
	accountRows, err := s.db.Query(`SELECT id, website_id, name FROM accounts ORDER BY id`)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for accountRows.Next() {
		var id, websiteID int
		var name string
		if accountRows.Scan(&id, &websiteID, &name) != nil {
			continue
		}
		if site := sites[websiteID]; site != nil {
			site.Accounts = append(site.Accounts, map[string]any{"id": id, "name": name})
		}
	}
	accountRows.Close()
	websites := []any{}
	for _, id := range siteOrder {
		site := sites[id]
		websites = append(websites, map[string]any{
			"id": site.ID, "tool_id": site.ToolID, "name": site.Name, "domain": site.Domain, "kind": site.Kind, "accounts": site.Accounts,
		})
	}
	if credentials == nil {
		credentials = []any{}
	}
	if jobs == nil {
		jobs = []any{}
	}
	writeJSON(w, 200, map[string]any{
		"providers":   s.automationProviders(),
		"credentials": credentials,
		"websites":    websites,
		"jobs":        jobs,
	})
}
