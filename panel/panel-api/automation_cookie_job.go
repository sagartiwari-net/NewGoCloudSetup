package main

import (
	"crypto/sha256"
	"errors"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	"panel-api/automation"
)

// A cookie-only provider has no login the worker could use: everything it needs (cookie, user agent,
// proxy) is on the mapped account. Its job gets a credential row of its own, because jobs hang on one,
// and nobody has to fill that in.
const cookieOnlyUsername = "cookie only"

var errCookieChanged = errors.New("the account got a new cookie during this run, so that one was kept")

func cookieOnlyProvider(provider string) bool { return provider == "sellthetrend" }

// cookieOnlyAccount is the account a run works on. A job can name one account or leave it open: then it
// follows the account of the website whose cookie was saved last, so accounts can be added or replaced
// without touching the job. Accounts with a job of their own, and ones switched off by hand, are left out.
func (s *server) cookieOnlyAccount(job automationJobRow) int {
	var id int
	if job.TargetAccountID > 0 && s.db.QueryRow(`SELECT id FROM accounts WHERE id=? AND website_id=?`, job.TargetAccountID, job.TargetWebsiteID).Scan(&id) == nil {
		return id
	}
	_ = s.db.QueryRow(`SELECT id FROM accounts WHERE website_id=? AND TRIM(COALESCE(cookie,''))<>'' AND LOWER(status) NOT IN ('inactive','blocked')
		AND id NOT IN (SELECT target_account_id FROM automation_jobs WHERE provider=? AND id<>? AND enabled=1)
		ORDER BY cookie_updated_at DESC, id DESC LIMIT 1`, job.TargetWebsiteID, job.Provider, job.ID).Scan(&id)
	return id
}

func (s *server) createCookieOnlyCredential(name, provider, stamp string) (int, error) {
	res, err := s.db.Exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at) VALUES (?,?,?,'',?,?)`,
		name, provider, cookieOnlyUsername, stamp, stamp)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	return int(id), err
}

// dropCookieOnlyCredential removes the row made for a deleted job.
func (s *server) dropCookieOnlyCredential(id int) {
	var used int
	if id <= 0 || s.db.QueryRow(`SELECT COUNT(*) FROM automation_jobs WHERE credential_id=?`, id).Scan(&used) != nil || used > 0 {
		return
	}
	res, err := s.db.Exec(`DELETE FROM automation_credentials WHERE id=? AND username=? AND password_enc=''`, id, cookieOnlyUsername)
	if err != nil {
		return
	}
	if n, _ := res.RowsAffected(); n > 0 {
		_, _ = s.db.Exec(`DELETE FROM automation_storage WHERE credential_id=?`, id)
	}
}

// readAccountProxy gives the proxy customers of this account go through, read the way the tools read it:
// a line without a scheme is SOCKS5. set is true when the account has a proxy, even an unusable one.
func (s *server) readAccountProxy(accountID int) (proxy *url.URL, set bool) {
	var raw string
	if s.db.QueryRow(`SELECT CASE WHEN TRIM(COALESCE(p.endpoint, '')) != '' THEN p.endpoint ELSE COALESCE(a.proxy, '') END
		FROM accounts a LEFT JOIN proxies p ON p.id=a.proxy_id WHERE a.id=?`, accountID).Scan(&raw) != nil {
		return nil, false
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, false
	}
	parsed, err := url.Parse(normalizeProxyURL("socks5", raw))
	if err != nil || parsed.Host == "" {
		return nil, true
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https", "socks5", "socks5h":
		return parsed, true
	}
	return nil, true
}

func (s *server) accountCookieText(accountID int) string {
	var raw string
	_ = s.db.QueryRow(`SELECT COALESCE(cookie, '') FROM accounts WHERE id=?`, accountID).Scan(&raw)
	return raw
}

// signedOut remembers which cookie of a job the site refused. Asking again every few minutes cannot
// revive it, so the timer waits until the cookie, user agent or proxy changes. Run now always asks.
var signedOut sync.Map // job id -> [32]byte

func cookieFingerprint(parts ...string) [32]byte {
	return sha256.Sum256([]byte(strings.Join(parts, "\x00")))
}

func (s *server) waitingForCookie(job automationJobRow, print [32]byte) bool {
	if seen, ok := signedOut.Load(job.ID); !ok || seen != print {
		return false
	}
	var cause string
	_ = s.db.QueryRow(`SELECT run_cause FROM automation_jobs WHERE id=?`, job.ID).Scan(&cause)
	if cause == "manual" {
		return false
	}
	_, _ = s.db.Exec(`UPDATE automation_jobs SET running=0, run_cause='', wake_website_id=0, updated_at=? WHERE id=?`,
		time.Now().UTC().Format(time.RFC3339), job.ID)
	log.Printf("[automation] job %d still waiting for a new cookie", job.ID)
	return true
}

func proxyText(proxy *url.URL) string {
	if proxy == nil {
		return ""
	}
	return proxy.String()
}

func proxySecrets(proxy *url.URL) []string {
	if proxy == nil || proxy.User == nil {
		return nil
	}
	password, _ := proxy.User.Password()
	return []string{proxy.User.String(), password}
}

var errNoCookieAccount = &automation.PageError{Kind: errors.New("no account with a cookie yet. Add the cookie and user agent in Mapped Accounts")}

var errAccountProxy = &automation.PageError{Kind: errors.New("the account's proxy could not be read. Check it in Mapped Accounts")}
