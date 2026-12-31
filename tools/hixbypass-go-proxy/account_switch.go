package main

import (
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	hixSwapMu   sync.Mutex
	hixSwapAt   = map[string]time.Time{}
	hixTriedMu  sync.Mutex
	hixTriedAcc = map[string]map[int]bool{}

	// Last swap outcome per panel session so debounce still blocks dead upstream traffic.
	hixOutcomeMu sync.Mutex
	hixOutcome   = map[string]string{} // "logged_out" | "switched:<name>"
)

func hixMarkTried(sessionToken string, id int) {
	if sessionToken == "" || id <= 0 {
		return
	}
	hixTriedMu.Lock()
	defer hixTriedMu.Unlock()
	if hixTriedAcc[sessionToken] == nil {
		hixTriedAcc[sessionToken] = map[int]bool{}
	}
	hixTriedAcc[sessionToken][id] = true
}

func hixSetOutcome(sessionToken, outcome string) {
	if sessionToken == "" || outcome == "" {
		return
	}
	hixOutcomeMu.Lock()
	hixOutcome[sessionToken] = outcome
	hixOutcomeMu.Unlock()
}

func hixGetOutcome(sessionToken string) string {
	hixOutcomeMu.Lock()
	defer hixOutcomeMu.Unlock()
	return hixOutcome[sessionToken]
}

func hixAllowSwap(sessionToken string) bool {
	if sessionToken == "" {
		return false
	}
	hixSwapMu.Lock()
	defer hixSwapMu.Unlock()
	if t, ok := hixSwapAt[sessionToken]; ok && time.Since(t) < 8*time.Second {
		return false
	}
	hixSwapAt[sessionToken] = time.Now()
	return true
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
	hixMarkTried(sessionToken, currentID)

	hixTriedMu.Lock()
	tried := hixTriedAcc[sessionToken]
	hixTriedMu.Unlock()

	var websiteID int
	_ = db.QueryRow(`SELECT website_id FROM live_sessions WHERE session_token=?`, sessionToken).Scan(&websiteID)
	if websiteID <= 0 {
		websiteID = panelWebsiteIDForDomain(db, cfg.PublicHost)
	}
	rows, err := db.Query(panelAccountSelect+`
		WHERE a.website_id = ? AND a.status = 'active' AND a.cookie != ''
		`+panelAccountOrder, websiteID)
	if err != nil {
		return ToolAccount{}, err
	}
	defer rows.Close()

	var next ToolAccount
	found := false
	for rows.Next() {
		acc, scanErr := scanPanelAccount(rows)
		if scanErr != nil {
			continue
		}
		if acc.ID == currentID || (tried != nil && tried[acc.ID]) {
			continue
		}
		next = acc
		found = true
		break
	}
	_ = rows.Close()

	if !found {
		// Fallback: any other active account once all "tried" are exhausted.
		acc, err := scanPanelAccount(db.QueryRow(panelAccountSelect+`
			WHERE a.website_id = ? AND a.status = 'active' AND a.cookie != '' AND a.id != ?
			`+panelAccountOrder+` LIMIT 1`, websiteID, currentID))
		if err != nil {
			if currentID > 0 {
				_, _ = db.Exec(`UPDATE accounts SET failure_count=failure_count+1 WHERE id=?`, currentID)
			}
			if websiteID > 0 {
				tmRecordSwitchLogout(db, websiteID, username, currentName, "(none)", "no_other_active:"+reason)
			}
			log.Printf("[SWAP] no other active account current=%s(%d) reason=%s user=%s",
				currentName, currentID, reason, username)
			return ToolAccount{}, fmt.Errorf("no other active account")
		}
		next = acc
	}

	if currentID > 0 {
		_, _ = db.Exec(`UPDATE accounts SET failure_count=failure_count+1 WHERE id=?`, currentID)
	}
	_, _ = db.Exec(`UPDATE accounts SET last_used_at=? WHERE id=?`, now, next.ID)
	if sessionToken != "" {
		_, _ = db.Exec(`UPDATE live_sessions SET assigned_account_id=? WHERE session_token=?`, next.ID, sessionToken)
	}
	if websiteID > 0 {
		tmRecordSwitchLogout(db, websiteID, username, currentName, next.Name, reason)
	}
	log.Printf("[SWAP] '%s' (ID:%d) → '%s' (ID:%d) reason=%s user=%s",
		currentName, currentID, next.Name, next.ID, reason, username)
	log.Printf("[LB] switched '%s' (ID:%d) -> '%s' (ID:%d) reason=%s", currentName, currentID, next.Name, next.ID, reason)
	return next, nil
}

func renderHixSwitchingPage(w http.ResponseWriter, cfg Config) {
	home := cfg.HomePath
	if home == "" {
		home = "/"
	}
	writeLightCard(w, http.StatusOK, lightCard{
		Title:    "Loading",
		Heading:  "Loading",
		Message:  "Please wait a moment.",
		Spin:     true,
		Redirect: home,
	})
}

func renderHixLoggedOutPage(w http.ResponseWriter, cfg Config) {
	writeLightCard(w, http.StatusOK, lightCard{
		Title:   "Temporarily Unavailable",
		Heading: "Temporarily Unavailable",
		Message: "HIX Bypass is temporarily unavailable. Please contact support.",
	})
}

func writeHixSwapResponse(w http.ResponseWriter, r *http.Request, cfg Config, outcome string) bool {
	if strings.HasPrefix(outcome, "switched:") {
		if isDocumentNavigation(r) || strings.Contains(r.Header.Get("Accept"), "text/html") {
			renderHixSwitchingPage(w, cfg)
			return true
		}
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-TM-Account-Switch", "1")
		w.Header().Set("Access-Control-Expose-Headers", "X-TM-Account-Switch")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte(`{"error":"account_switched","message":"retry"}`))
		return true
	}
	// logged_out / unknown → stop dead API spam
	if wantsLightDenied(r, r.URL.Path) || isDocumentNavigation(r) ||
		strings.Contains(r.Header.Get("Accept"), "text/html") {
		renderHixLoggedOutPage(w, cfg)
		return true
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-TM-Account-Switch", "1")
	w.Header().Set("Access-Control-Expose-Headers", "X-TM-Account-Switch")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write([]byte(`{"error":"account_logged_out","message":"HIX Bypass is temporarily unavailable. Please contact support."}`))
	return true
}

// tryHixAccountSwap rotates the panel account and writes either a switching page
// (documents) or a JSON response with X-TM-Account-Switch (APIs).
func tryHixAccountSwap(w http.ResponseWriter, r *http.Request, cfg Config, panelUser string, currentID int, currentName, reason string) bool {
	if !usesPanelAccountMode(cfg) || cfg.BypassAuth {
		return false
	}
	token := ctSessionToken(r)
	if token == "" || currentID <= 0 {
		return false
	}

	if !hixAllowSwap(token) {
		outcome := hixGetOutcome(token)
		if outcome == "" {
			outcome = "logged_out"
		}
		log.Printf("[SWAP] debounce reuse outcome=%s reason=%s", outcome, reason)
		return writeHixSwapResponse(w, r, cfg, outcome)
	}

	next, err := panelSwitchAccount(cfg, token, currentID, currentName, panelUser, reason)
	if err != nil {
		log.Printf("[SWAP] failed reason=%s current=%s(%d): %v", reason, currentName, currentID, err)
		hixSetOutcome(token, "logged_out")
		return writeHixSwapResponse(w, r, cfg, "logged_out")
	}
	outcome := "switched:" + next.Name
	hixSetOutcome(token, outcome)
	return writeHixSwapResponse(w, r, cfg, outcome)
}
