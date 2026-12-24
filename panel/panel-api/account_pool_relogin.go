package main

import (
	"sync"
	"time"
)

// poolLoggedOut is the reason-status of an account whose Semrush session
// ended. The password may well be fine, so it is logged in again; only
// Semrush's own answer to that login makes it disabled or bad_creds.
const poolLoggedOut = "logged_out"

const (
	// Requests that started with the old cookie may still report a logout.
	poolLateReport = 45 * time.Second
	// One new login per hour: an account that is thrown out again right away
	// would otherwise log in all day long.
	poolReloginEvery = time.Hour
)

var (
	poolReloginMu sync.Mutex
	poolReloginAt = map[int]time.Time{}
)

func poolReloginAllowed(accountID int, now time.Time) bool {
	poolReloginMu.Lock()
	defer poolReloginMu.Unlock()
	if last, ok := poolReloginAt[accountID]; ok && now.Sub(last) < poolReloginEvery {
		return false
	}
	poolReloginAt[accountID] = now
	return true
}

// releaseLoggedOutPool takes a logged out account out of use and drops its dead
// cookie. relogin says to log it in now; late that the report is about an older
// session and must be ignored. Accounts that are not active are left as they are.
func (s *server) releaseLoggedOutPool(websiteID, accountID int, reason string) (relogin, late bool) {
	var status, cookieAt string
	if s.db.QueryRow(`SELECT status, COALESCE(cookie_updated_at,'') FROM account_pool WHERE id=? AND website_id=?`, accountID, websiteID).
		Scan(&status, &cookieAt) != nil || status != "active" {
		return false, false
	}
	now := time.Now()
	if t, err := time.Parse(time.RFC3339, cookieAt); err == nil && now.Sub(t) < poolLateReport {
		return false, true
	}
	next, until, msg := "standby", "", "Logged out by Semrush: "+reason
	relogin = poolReloginAllowed(accountID, now)
	if !relogin {
		next, until = "cooldown", now.UTC().Add(poolReloginEvery).Format(time.RFC3339)
		msg = "Logged out again within an hour of a new login, next try in 1 hour: " + reason
	}
	_, _ = s.db.Exec(`UPDATE account_pool SET status=?, cookie='', cookie_updated_at='', last_error=?, cooldown_until=?, failed_at=? WHERE id=? AND website_id=?`,
		next, msg, until, now.UTC().Format(time.RFC3339), accountID, websiteID)
	return relogin, false
}
