package main

import (
	"database/sql"
	"fmt"
	"log"
	"sort"
	"sync"
	"time"
)

// A customer keeps one ChatGPT account ("home"), because old chats live in it.
// While home is logged out or out of messages, a temporary account is used and
// the customer returns home on a later visit. Home changes for good only when
// it was removed from the panel or stayed down for homeGivenUpAfter.
const (
	homeGivenUpAfter  = 24 * time.Hour
	homeCountedFor    = 30 * 24 * time.Hour
	assignTimeLayout  = time.RFC3339
	panelUserAccounts = "chatgpt_user_accounts"
	panelAccountRests = "chatgpt_account_rests"
)

type userAccount struct {
	found     bool
	home      int
	temp      int
	downSince string
}

type homeState int

const (
	homeUsable homeState = iota
	homeResting
	homeDown
	homeRemoved
)

// panelProbe is swapped in tests.
var panelProbe = probeChatGPTSession

var (
	assignTablesMu    sync.Mutex
	assignTablesReady bool
)

func ensureAssignTables(db *sql.DB) error {
	assignTablesMu.Lock()
	defer assignTablesMu.Unlock()
	if assignTablesReady {
		return nil
	}
	for _, q := range []string{
		`CREATE TABLE IF NOT EXISTS ` + panelUserAccounts + ` (
			website_id BIGINT NOT NULL,
			username VARCHAR(191) NOT NULL,
			home_account_id BIGINT NOT NULL DEFAULT 0,
			temp_account_id BIGINT NOT NULL DEFAULT 0,
			home_down_since VARCHAR(40) NOT NULL DEFAULT '',
			updated_at VARCHAR(40) NOT NULL DEFAULT '',
			PRIMARY KEY (website_id, username)
		)`,
		`CREATE TABLE IF NOT EXISTS ` + panelAccountRests + ` (
			account_id BIGINT NOT NULL PRIMARY KEY,
			rest_until VARCHAR(40) NOT NULL DEFAULT '',
			reason VARCHAR(191) NOT NULL DEFAULT ''
		)`,
	} {
		if _, err := db.Exec(q); err != nil {
			return err
		}
	}
	assignTablesReady = true
	return nil
}

// cookieRoot maps a linked account to the one it gets its cookie from. Both are
// the same ChatGPT login, so a message limit covers both.
func cookieRoot(db *sql.DB, accountID int) int {
	var source int
	_ = db.QueryRow(`SELECT source_account_id FROM account_cookie_links WHERE follower_account_id=? LIMIT 1`, accountID).Scan(&source)
	if source > 0 {
		return source
	}
	return accountID
}

func restPanelAccount(db *sql.DB, accountID int, until time.Time, reason string) {
	if err := ensureAssignTables(db); err != nil {
		log.Printf("[LIMIT] rest table: %v", err)
		return
	}
	if len(reason) > 180 {
		reason = reason[:180]
	}
	stamp := until.UTC().Format(assignTimeLayout)
	if _, err := db.Exec(`INSERT INTO `+panelAccountRests+` (account_id, rest_until, reason) VALUES (?,?,?)
		ON DUPLICATE KEY UPDATE rest_until=VALUES(rest_until), reason=VALUES(reason)`, cookieRoot(db, accountID), stamp, reason); err != nil {
		log.Printf("[LIMIT] rest account %d: %v", accountID, err)
	}
}

// restingAccounts returns the listed accounts that are out of messages, with the end time.
func restingAccounts(db *sql.DB, accounts []ToolAccount, now time.Time) map[int]string {
	resting := map[int]string{}
	rows, err := db.Query(`SELECT account_id, rest_until FROM `+panelAccountRests+` WHERE rest_until > ?`, now.UTC().Format(assignTimeLayout))
	if err != nil {
		return resting
	}
	byRoot := map[int]string{}
	for rows.Next() {
		var id int
		var until string
		if rows.Scan(&id, &until) == nil {
			byRoot[id] = until
		}
	}
	rows.Close()
	if len(byRoot) == 0 {
		return resting
	}
	for _, acc := range accounts {
		if until, ok := byRoot[cookieRoot(db, acc.ID)]; ok {
			resting[acc.ID] = until
		}
	}
	return resting
}

// accountLoads counts, per account, customers who live there plus those using it now.
func accountLoads(db *sql.DB, websiteID int, now time.Time) map[int]int {
	loads := map[int]int{}
	for _, q := range []struct {
		sql  string
		from time.Time
	}{
		{`SELECT home_account_id, COUNT(*) FROM ` + panelUserAccounts + ` WHERE website_id=? AND updated_at > ? GROUP BY home_account_id`, now.Add(-homeCountedFor)},
		{`SELECT assigned_account_id, COUNT(*) FROM live_sessions WHERE website_id=? AND expires_at > ? GROUP BY assigned_account_id`, now},
	} {
		rows, err := db.Query(q.sql, websiteID, q.from.UTC().Format(assignTimeLayout))
		if err != nil {
			continue
		}
		for rows.Next() {
			var id, n int
			if rows.Scan(&id, &n) == nil {
				loads[id] += n
			}
		}
		rows.Close()
	}
	return loads
}

func loadUserAccount(db *sql.DB, websiteID int, username string) userAccount {
	var u userAccount
	if username == "" {
		return u
	}
	if db.QueryRow(`SELECT home_account_id, temp_account_id, home_down_since FROM `+panelUserAccounts+` WHERE website_id=? AND username=?`,
		websiteID, username).Scan(&u.home, &u.temp, &u.downSince) == nil && u.home > 0 {
		u.found = true
		return u
	}
	// First visit after this was added: the account of the last session has the chats.
	_ = db.QueryRow(`SELECT assigned_account_id FROM live_sessions WHERE website_id=? AND username=? ORDER BY id DESC LIMIT 1`, websiteID, username).Scan(&u.home)
	u.found = u.home > 0
	return u
}

func saveUserAccount(db *sql.DB, websiteID int, username string, u userAccount, now time.Time) {
	if username == "" || u.home <= 0 {
		return
	}
	if _, err := db.Exec(`INSERT INTO `+panelUserAccounts+` (website_id, username, home_account_id, temp_account_id, home_down_since, updated_at) VALUES (?,?,?,?,?,?)
		ON DUPLICATE KEY UPDATE home_account_id=VALUES(home_account_id), temp_account_id=VALUES(temp_account_id), home_down_since=VALUES(home_down_since), updated_at=VALUES(updated_at)`,
		websiteID, username, u.home, u.temp, u.downSince, now.UTC().Format(assignTimeLayout)); err != nil {
		log.Printf("[LB] remember account user=%s: %v", username, err)
	}
}

// orderAccounts puts the best choice first: home, the current temporary
// account, then the least loaded. Accounts out of messages come last, the one
// that recovers first in front, so a customer is never turned away for a limit.
func orderAccounts(accounts []ToolAccount, u userAccount, resting map[int]string, loads map[int]int) []ToolAccount {
	out := append([]ToolAccount(nil), accounts...)
	own := func(id int) int {
		switch id {
		case u.home:
			return 0
		case u.temp:
			return 1
		}
		return 2
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].ID, out[j].ID
		ra, rb := resting[a], resting[b]
		if (ra == "") != (rb == "") {
			return ra == ""
		}
		if own(a) != own(b) {
			return own(a) < own(b)
		}
		if ra != rb {
			return ra < rb
		}
		return loads[a] < loads[b]
	})
	return out
}

// nextUserAccount decides what to remember after the customer got chosen.
func nextUserAccount(u userAccount, chosen int, state homeState, now time.Time) userAccount {
	if !u.found || chosen == u.home || state == homeRemoved {
		return userAccount{found: true, home: chosen}
	}
	u.temp = chosen
	if state != homeDown {
		u.downSince = ""
		return u
	}
	since, err := time.Parse(assignTimeLayout, u.downSince)
	if err != nil {
		u.downSince = now.UTC().Format(assignTimeLayout)
		return u
	}
	if now.Sub(since) >= homeGivenUpAfter {
		return userAccount{found: true, home: chosen}
	}
	return u
}

// pickPanelAccount chooses and remembers the account for one customer.
// excludeID is the account they are being moved away from. With restedOK false
// an account that is out of messages is not an answer.
func pickPanelAccount(cfg Config, websiteID int, username string, excludeID int, restedOK bool) (ToolAccount, error) {
	accounts, err := listActivePanelAccounts(cfg, websiteID, excludeID)
	if err != nil {
		return ToolAccount{}, err
	}
	if len(accounts) == 0 {
		return ToolAccount{}, fmt.Errorf("no active account")
	}
	db, err := openPanelDB(cfg)
	if err != nil {
		return ToolAccount{}, err
	}
	now := time.Now()
	var u userAccount
	resting, loads := map[int]string{}, map[int]int{}
	remember := true
	if err := ensureAssignTables(db); err != nil {
		// Still hand out an account; only the memory is missing.
		log.Printf("[LB] account memory unavailable: %v", err)
		remember = false
	} else {
		u = loadUserAccount(db, websiteID, username)
		resting = restingAccounts(db, accounts, now)
		loads = accountLoads(db, websiteID, now)
	}
	dead := map[int]bool{}
	var lastErr error
	for _, acc := range orderAccounts(accounts, u, resting, loads) {
		if resting[acc.ID] != "" && !restedOK {
			continue
		}
		if ok, reason := sessionAliveWithin(cfg, acc, 0); !ok {
			log.Printf("[LB] skip '%s' (ID:%d) session_probe=%s", acc.Name, acc.ID, reason)
			lastErr = fmt.Errorf("session_probe:%s", reason)
			dead[acc.ID] = true
			continue
		}
		if remember {
			state := homeStateNow(db, websiteID, u, excludeID, dead, now)
			next := nextUserAccount(u, acc.ID, state, now)
			saveUserAccount(db, websiteID, username, next, now)
			if next.home != acc.ID {
				log.Printf("[LB] temporary account '%s' (ID:%d) for user=%s, home ID:%d", acc.Name, acc.ID, username, next.home)
			}
		}
		return acc, nil
	}
	if lastErr != nil {
		return ToolAccount{}, fmt.Errorf("all ChatGPT cookies logged out (%d tried): %w", len(accounts), lastErr)
	}
	return ToolAccount{}, fmt.Errorf("no account with messages left (%d checked)", len(accounts))
}

func homeStateNow(db *sql.DB, websiteID int, u userAccount, excludeID int, dead map[int]bool, now time.Time) homeState {
	if !u.found {
		return homeRemoved
	}
	var status string
	switch err := db.QueryRow(`SELECT status FROM accounts WHERE id=? AND website_id=?`, u.home, websiteID).Scan(&status); {
	case err == sql.ErrNoRows:
		return homeRemoved
	case err != nil:
		return homeUsable
	}
	if dead[u.home] || status != "active" {
		return homeDown
	}
	if resting := restingAccounts(db, []ToolAccount{{ID: u.home}}, now); resting[u.home] != "" {
		return homeResting
	}
	if u.home == excludeID {
		return homeDown
	}
	return homeUsable
}
