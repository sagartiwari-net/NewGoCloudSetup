package main

import (
	"log"
	"strings"
	"sync"
	"time"
)

const (
	logoutSignalGap  = 2 * time.Minute
	logoutConfirmGap = 30 * time.Second
)

var logoutSignalSeen, logoutConfirmSeen sync.Map

// firstWithin reports true once per gap for an account.
func firstWithin(seen *sync.Map, accountID int, gap time.Duration) bool {
	now := time.Now()
	if prev, ok := seen.Load(accountID); ok && now.Sub(prev.(time.Time)) < gap {
		return false
	}
	seen.Store(accountID, now)
	return true
}

func logoutReasonNeedsLogin(reason string) bool {
	return strings.HasPrefix(reason, "logged_out") || reason == "empty_cookie"
}

// signalPanelLogout asks the panel to run the login job for this account's website.
func signalPanelLogout(cfg Config, accountID int, reason string) {
	if !usesPanelAccountMode(cfg) || accountID <= 0 || !logoutReasonNeedsLogin(reason) {
		return
	}
	if !firstWithin(&logoutSignalSeen, accountID, logoutSignalGap) {
		return
	}
	db, err := openPanelDB(cfg)
	if err != nil {
		logoutSignalSeen.Delete(accountID)
		return
	}
	var websiteID, sourceSite int
	_ = db.QueryRow(`SELECT website_id FROM accounts WHERE id=?`, accountID).Scan(&websiteID)
	// A linked account gets its cookie from another website, and the job belongs to that one.
	_ = db.QueryRow(`SELECT a.website_id FROM account_cookie_links l JOIN accounts a ON a.id=l.source_account_id WHERE l.follower_account_id=? LIMIT 1`, accountID).Scan(&sourceSite)
	now := time.Now().UTC().Format(time.RFC3339)
	for i, id := range []int{websiteID, sourceSite} {
		if id <= 0 || (i == 1 && id == websiteID) {
			continue
		}
		if _, err := db.Exec(`INSERT INTO automation_signals (website_id, created_at, state) VALUES (?,?,'pending')`, id, now); err != nil {
			logoutSignalSeen.Delete(accountID)
			log.Printf("[AUTOMATION] logout signal failed account=%d website=%d: %v", accountID, id, err)
			return
		}
		log.Printf("[AUTOMATION] logout signal sent account=%d website=%d reason=%s", accountID, id, reason)
	}
}

// confirmPanelLogout re-checks the account a customer was moved away from. The probe sends the signal if it is dead.
func confirmPanelLogout(cfg Config, accountID int) {
	if accountID <= 0 || !firstWithin(&logoutConfirmSeen, accountID, logoutConfirmGap) {
		return
	}
	db, err := openPanelDB(cfg)
	if err != nil {
		return
	}
	acc, err := scanPanelAccount(db.QueryRow(panelAccountSelect+` WHERE a.id = ?`, accountID))
	if err != nil {
		return
	}
	sessionAliveWithin(cfg, acc, 0)
}
