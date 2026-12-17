package main

// Two extra limits for the Ahrefs proxy, next to the existing daily credits and weekly exports:
//   - per-minute credits  (website default / per-user meter key "per_min_limit", -1 = unlimited, 0 = block)
//   - daily export rows   (meter key "exports_daily", resets every day like credits)
// Both are checked BEFORE the request goes anywhere (cache or Ahrefs), and both are counted for the user
// even when the answer comes from the cache, so a user cannot hammer the proxy.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"time"
)

const (
	ahrefsKeyPerMin      = "per_min_limit"
	ahrefsKeyDailyExport = "exports_daily"
)

// ahrefsCreditsLastMinute sums the credits billed to the user in the last 60 seconds.
func ahrefsCreditsLastMinute(username, host string) int {
	db, err := openAhrefsPanel()
	if err != nil {
		return 0
	}
	websiteID := ahrefsWebsiteIDForUser(db, username, host)
	if websiteID == 0 {
		return 0
	}
	since := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339)
	var n int
	_ = db.QueryRow(`SELECT COALESCE(SUM(amount),0) FROM usage_events WHERE website_id=? AND username=? AND limit_key='credits' AND timestamp>=?`,
		websiteID, username, since).Scan(&n)
	return n
}

// ahrefsMinuteBlocked: true (and the 403 is written) when this request would exceed the per-minute credit cap.
func ahrefsMinuteBlocked(w http.ResponseWriter, r *http.Request, username, host string, hit ahrefsLimitHit) bool {
	if hit.key != "credits" || hit.isExport {
		return false
	}
	msg, used, limit := ahrefsMinuteBlockMsg(username, host, hit.amount)
	if msg == "" {
		return false
	}
	ahrefsBlockExtra(w, r, "minute_credit_limit_reached", "Too Many Requests", msg, used, limit)
	return true
}

// ahrefsMinuteBlockMsg is "" while the user is under the per-minute credit cap.
func ahrefsMinuteBlockMsg(username, host string, amount int) (msg string, used, limit int) {
	view, _, found := ahrefsMeterViewOnHost(username, host, ahrefsKeyPerMin, -1, 0)
	if !found || view.limit < 0 {
		return "", 0, 0
	}
	used = ahrefsCreditsLastMinute(username, host)
	if view.limit > 0 && used+amount <= view.limit {
		return "", used, view.limit
	}
	if view.limit == 0 {
		return "Requests are paused for this account right now. Please try again later.", used, 0
	}
	return fmt.Sprintf("Too many requests in a minute (%d / %d credits per minute). Please wait a minute and try again.", used, view.limit), used, view.limit
}

// ahrefsDailyExportBlocked: true (and the 403 is written) when the export would pass today's row cap.
func ahrefsDailyExportBlocked(w http.ResponseWriter, r *http.Request, username, host string, ask int) bool {
	msg, used, limit := ahrefsDailyExportBlock(username, host, ask)
	if msg == "" {
		return false
	}
	ahrefsBlockExtra(w, r, "daily_export_limit_reached", "Daily Export Limit Reached", msg, used, limit)
	return true
}

// ahrefsDailyExportMsg is "" while an export of ask rows still fits today's row cap.
func ahrefsDailyExportMsg(username, host string, ask int) string {
	msg, _, _ := ahrefsDailyExportBlock(username, host, ask)
	return msg
}

func ahrefsDailyExportBlock(username, host string, ask int) (msg string, used, limit int) {
	view, _, found := ahrefsMeterViewOnHost(username, host, ahrefsKeyDailyExport, -1, 1)
	if !found || view.limit < 0 {
		return "", 0, 0
	}
	if view.limit > 0 && view.used < view.limit && (ask <= 0 || view.used+ask <= view.limit) {
		return "", view.used, view.limit
	}
	if view.limit == 0 {
		return "Exports are turned off for this account.", view.used, 0
	}
	return fmt.Sprintf("Daily export row limit reached (%d / %d rows). It resets at midnight; your weekly limit is separate.", view.used, view.limit), view.used, view.limit
}

func ahrefsBlockExtra(w http.ResponseWriter, r *http.Request, code, title, msg string, used, limit int) {
	log.Printf("[LIMITS] blocked %s path=%s used=%d limit=%d", code, r.URL.Path, used, limit)
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Limit-Reached", code)
	if r.URL.Path != "" && (len(r.URL.Path) > 3 && r.URL.Path[:4] == "/v4/") || r.Header.Get("Accept") == "application/json" {
		payload, _ := json.Marshal(map[string]interface{}{"error": code, "message": msg, "used": used, "limit": limit})
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(payload)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><meta charset="UTF-8"><title>` + title + `</title><style>body{min-height:100vh;display:flex;align-items:center;justify-content:center;margin:0;background:#eef3f8;font-family:system-ui,sans-serif;color:#0f172a}.card{width:min(440px,100%);background:#fff;border-radius:28px;box-shadow:0 24px 60px rgba(15,23,42,.08);padding:48px 36px;text-align:center}h1{font-size:28px;margin:0 0 12px}p{color:#64748b;line-height:1.5}</style></head><body><div class="card"><h1>` + title + `</h1><p>` + msg + `</p></div></body></html>`))
}

// ahrefsBumpMeter adds to a meter row only (no usage event), creating the row from the website default.
func ahrefsBumpMeter(username, host, key, label string, resetDays, amount int) {
	if username == "" || amount < 1 {
		return
	}
	db, err := openAhrefsPanel()
	if err != nil {
		return
	}
	websiteID := ahrefsWebsiteIDForUser(db, username, host)
	if websiteID == 0 {
		return
	}
	userID := ahrefsPreferredPanelUserID(db, websiteID, username)
	if userID == 0 {
		return
	}
	res, err := db.Exec(`UPDATE user_meters SET used = used + ? WHERE user_id=? AND "key"=?`, amount, userID, key)
	if n, _ := res.RowsAffected(); err == nil && n > 0 {
		return
	}
	view, _, _ := ahrefsMeterViewOnHost(username, host, key, -1, resetDays)
	// period_start is today's start (IST), as the panel's reset job writes it; an empty one made that job
	// rebuild this number from usage events, which a daily export does not have, and wiped it to 0.
	_, _ = db.Exec(`INSERT INTO user_meters (user_id, "key", label, reset_days, used, "limit", is_custom, period_start) VALUES (?,?,?,?,?,?,0,?)`,
		userID, key, label, resetDays, amount, view.limit, ahrefsPeriodStart(resetDays, time.Now()))
}

// ahrefsPeriodStart matches the panel's periodStartIST: midnight IST (resetDays-1 days back), as UTC RFC3339.
func ahrefsPeriodStart(resetDays int, now time.Time) string {
	if resetDays < 1 {
		resetDays = 1
	}
	ist := time.FixedZone("IST", 5*3600+30*60)
	l := now.In(ist)
	day := time.Date(l.Year(), l.Month(), l.Day(), 0, 0, 0, 0, ist)
	return day.AddDate(0, 0, -(resetDays - 1)).UTC().Format(time.RFC3339)
}
