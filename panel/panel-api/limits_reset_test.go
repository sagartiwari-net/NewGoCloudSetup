package main

import (
	"path/filepath"
	"testing"
	"time"
)

// The reset job rebuilds a meter from usage events when its period is not stored. A daily export has no event
// of its own (it is the weekly export's), so it must be rebuilt from those, not wiped to 0.
func TestMeterRebuildKeepsDailyExport(t *testing.T) {
	t.Setenv("GT4RENTS_MYSQL_PASSWORD", "")
	db := openDB(filepath.Join(t.TempDir(), "panel.db"))
	t.Cleanup(func() { _ = db.Close() })
	s := &server{db: db}
	res, err := db.Exec(`INSERT INTO panel_users (website_id, username, status) VALUES (7, 'u', 'active')`)
	if err != nil {
		t.Fatal(err)
	}
	uid, _ := res.LastInsertId()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, m := range []struct {
		key   string
		days  int
		used  int
		start string
	}{{"credits", 1, 2, ""}, {"exports", 7, 12, ""}, {"exports_daily", 1, 10, ""}, {"exports_daily_ok", 1, 4, periodStartIST(1, time.Now()).UTC().Format(time.RFC3339)}} {
		if _, err := db.Exec(`INSERT INTO user_meters (user_id, "key", label, reset_days, used, "limit", is_custom, period_start) VALUES (?,?,?,?,?,100,0,?)`, uid, m.key, m.key, m.days, m.used, m.start); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []struct {
		key    string
		amount int
	}{{"credits", 1}, {"credits", 1}, {"exports", 10}, {"exports", 2}} {
		if _, err := db.Exec(`INSERT INTO usage_events (website_id, username, limit_key, limit_label, reset_days, action, target_path, amount, timestamp) VALUES (7,'u',?,?,1,'a','p',?,?)`, e.key, e.key, e.amount, now); err != nil {
			t.Fatal(err)
		}
	}
	s.refreshLimits()
	used := func(key string) (n int) {
		_ = db.QueryRow(`SELECT used FROM user_meters WHERE user_id=? AND "key"=?`, uid, key).Scan(&n)
		return n
	}
	if used("credits") != 2 || used("exports") != 12 {
		t.Fatalf("credits %d exports %d", used("credits"), used("exports"))
	}
	if used("exports_daily") != 12 { // both of today's downloads, 10 + 2
		t.Fatalf("daily exports wiped or wrong: %d", used("exports_daily"))
	}
	if used("exports_daily_ok") != 4 { // period already stored: left alone
		t.Fatalf("meter with a stored period changed: %d", used("exports_daily_ok"))
	}
}
