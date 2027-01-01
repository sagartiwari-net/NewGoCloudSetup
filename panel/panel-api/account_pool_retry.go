package main

import (
	"log"
	"sync"
	"time"
)

// Auto-Pool accounts only log in when something happens: an account is added,
// the active one fails, or somebody presses a button. When that login hits a
// temporary error (captcha, proxy down), the website would stay below its number
// of accounts until the next such event. This loop tries again by itself.

const (
	poolRetryTick = time.Minute
	poolRetryMin  = 5 * time.Minute
	poolRetryMax  = time.Hour
)

type poolRetryState struct {
	fails   int
	next    time.Time
	running bool
	quiet   bool // this failure was already announced
}

var (
	poolRetryMu sync.Mutex
	poolRetries = map[int]*poolRetryState{}
)

// poolRetryDelay is the wait after the n-th failure in a row: 5, 10, 20, 40,
// then 60 minutes. Logging in more often only brings more captchas.
func poolRetryDelay(fails int) time.Duration {
	d := poolRetryMin
	for i := 1; i < fails && d < poolRetryMax; i++ {
		d *= 2
	}
	return min(d, poolRetryMax)
}

// resetPoolRetry drops the wait of one website, or of all with 0, because
// something changed that makes a new try worthwhile.
func resetPoolRetry(websiteID int) {
	poolRetryMu.Lock()
	defer poolRetryMu.Unlock()
	for id, st := range poolRetries {
		if websiteID == 0 || id == websiteID {
			st.fails, st.next, st.quiet = 0, time.Time{}, false
		}
	}
}

// poolRetryQuiet reports whether the same failure was already announced: only
// the first failed retry in a row sends a Telegram message.
func poolRetryQuiet(websiteID int) bool {
	poolRetryMu.Lock()
	defer poolRetryMu.Unlock()
	st := poolRetries[websiteID]
	return st != nil && st.quiet
}

func (s *server) pollAccountPoolRetry() {
	ticker := time.NewTicker(poolRetryTick)
	defer ticker.Stop()
	for range ticker.C {
		for _, wid := range s.poolWebsitesBelowLimit() {
			go s.retryAccountPool(wid)
		}
	}
}

// poolWebsitesBelowLimit lists websites with fewer active accounts than their
// auto login slots, and forgets the failures of every other website.
func (s *server) poolWebsitesBelowLimit() []int {
	rows, err := s.db.Query(`SELECT website_id,
		SUM(CASE WHEN status='active' AND LENGTH(COALESCE(cookie,''))>0 THEN 1 ELSE 0 END)
		FROM account_pool
		WHERE website_id>0 AND LOWER(tool_name)='semrush'
		GROUP BY website_id`)
	if err != nil {
		return nil
	}
	active := map[int]int{}
	for rows.Next() {
		var wid, n int
		if rows.Scan(&wid, &n) == nil {
			active[wid] = n
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil
	}
	var out []int
	idle := map[int]bool{}
	for wid, n := range active {
		if n < s.getAutoLoginSlotLimit(wid) {
			idle[wid] = true
			out = append(out, wid)
		}
	}
	poolRetryMu.Lock()
	defer poolRetryMu.Unlock()
	for wid, st := range poolRetries {
		if !idle[wid] && !st.running {
			delete(poolRetries, wid)
		}
	}
	return out
}

// poolRetryPossible is true when at least one account could really be tried
// now: not blocked, its cooldown over, and with a proxy that is not resting.
func (s *server) poolRetryPossible(websiteID int, now time.Time) bool {
	rows, err := s.db.Query(`SELECT proxy, LENGTH(COALESCE(cookie,'')) FROM account_pool
		WHERE website_id=? AND LOWER(tool_name)='semrush'
		AND (status='standby' OR (status='cooldown' AND cooldown_until<>'' AND cooldown_until<=?))`,
		websiteID, now.UTC().Format(time.RFC3339))
	if err != nil {
		return false
	}
	var proxies []string
	warm := false
	for rows.Next() {
		var proxy string
		var cookieLen int
		if rows.Scan(&proxy, &cookieLen) == nil {
			proxies = append(proxies, proxy)
			warm = warm || cookieLen > 0
		}
	}
	rows.Close()
	if warm {
		return true
	}
	seen := map[string]bool{}
	for _, proxy := range proxies {
		if seen[proxy] {
			continue
		}
		seen[proxy] = true
		for _, p := range s.listRotationProxies(websiteID, proxy) {
			if !isProxyInCooldown(p) {
				return true
			}
		}
	}
	return false
}

// retryAccountPool makes one try for a website below its number of accounts.
// Disabled and wrong-password accounts are never tried.
func (s *server) retryAccountPool(websiteID int) {
	now := time.Now()
	poolRetryMu.Lock()
	st := poolRetries[websiteID]
	if st == nil {
		st = &poolRetryState{}
		poolRetries[websiteID] = st
	}
	if st.running || now.Before(st.next) {
		poolRetryMu.Unlock()
		return
	}
	st.running, st.quiet = true, st.fails > 0
	poolRetryMu.Unlock()

	tried, ok := false, false
	defer func() {
		poolRetryMu.Lock()
		defer poolRetryMu.Unlock()
		st.running = false
		if !tried {
			return
		}
		if ok {
			st.fails, st.next = 0, time.Time{}
			return
		}
		st.fails++
		st.next = time.Now().Add(poolRetryDelay(st.fails))
		log.Printf("[account-pool] retry website_id=%d failed %d time(s), next try in %s", websiteID, st.fails, poolRetryDelay(st.fails))
	}()

	// Auto login switched off for this website, or its mapped account paused.
	if s.getAutoLoginSlotLimit(websiteID) <= 0 || s.isAutoPoolMirrorInactive(websiteID) || !s.poolRetryPossible(websiteID, now) {
		return
	}
	tried = true
	before := s.activePoolCount(websiteID)
	ok = s.fillAutoLoginSlots(websiteID, "auto_retry") == nil
	if after := s.activePoolCount(websiteID); after > before {
		log.Printf("[account-pool] retry website_id=%d -> %d of %d account(s) active", websiteID, after, s.getAutoLoginSlotLimit(websiteID))
	}
}
