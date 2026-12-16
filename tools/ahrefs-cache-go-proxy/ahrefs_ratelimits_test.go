package main

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Builds a tiny panel DB (same tables the proxy uses) and checks the two extra limits.
func TestExtraLimits(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	panelSQLiteForTest = path
	defer func() { panelSQLiteForTest = "" }()
	ahrefsPanelMu.Lock()
	if ahrefsPanel != nil {
		ahrefsPanel.Close()
		ahrefsPanel = nil
	}
	ahrefsPanelMu.Unlock()
	db, err := openAhrefsPanel()
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`CREATE TABLE websites (id INTEGER PRIMARY KEY, domain TEXT, default_limits_json TEXT)`,
		`CREATE TABLE panel_users (id INTEGER PRIMARY KEY, website_id INT, username TEXT, custom_limit_expire_at TEXT, limit_visibility TEXT)`,
		`CREATE TABLE user_meters (id INTEGER PRIMARY KEY, user_id INT, "key" TEXT, label TEXT, reset_days INT, used INT, "limit" INT, is_custom INT DEFAULT 0)`,
		`CREATE TABLE usage_events (id INTEGER PRIMARY KEY, website_id INT, username TEXT, limit_key TEXT, limit_label TEXT, reset_days INT, action TEXT, target_path TEXT, amount INT, timestamp TEXT)`,
		`CREATE TABLE live_sessions (id INTEGER PRIMARY KEY, website_id INT, username TEXT, expires_at TEXT)`,
		`INSERT INTO websites VALUES (1,'t.local','{"per_min_limit":3,"exports_daily":100}')`,
		`INSERT INTO panel_users (id,website_id,username) VALUES (1,1,'u')`,
		`INSERT INTO user_meters (user_id,"key",label,reset_days,used,"limit") VALUES (1,'exports_daily','Daily exports',1,90,100)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	ev := func(n int, ago time.Duration) {
		for i := 0; i < n; i++ {
			db.Exec(`INSERT INTO usage_events (website_id,username,limit_key,limit_label,reset_days,action,target_path,amount,timestamp) VALUES (1,'u','credits','Credits',1,'x','/',1,?)`,
				time.Now().UTC().Add(-ago).Format(time.RFC3339))
		}
	}
	hit := ahrefsLimitHit{key: "credits", amount: 1}
	r := httptest.NewRequest("GET", "/v4/seGetMetrics", nil)
	blocked := func(f func(w http.ResponseWriter) bool) (bool, int, string) {
		w := httptest.NewRecorder()
		b := f(w)
		body, _ := io.ReadAll(w.Result().Body)
		return b, w.Code, string(body)
	}
	ev(2, 5*time.Second)
	ev(5, 5*time.Minute) // old events must not count
	if b, _, _ := blocked(func(w http.ResponseWriter) bool { return ahrefsMinuteBlocked(w, r, "u", "t.local", hit) }); b {
		t.Fatal("2 credits in the last minute, cap 3: must pass")
	}
	ev(1, 1*time.Second)
	b, code, body := blocked(func(w http.ResponseWriter) bool { return ahrefsMinuteBlocked(w, r, "u", "t.local", hit) })
	if !b || code != 403 || len(body) == 0 {
		t.Fatalf("3 credits in the last minute, cap 3: must block, got %v %d %s", b, code, body)
	}
	// daily exports: 90 of 100 used
	if b, _, _ := blocked(func(w http.ResponseWriter) bool { return ahrefsDailyExportBlocked(w, r, "u", "t.local", 10) }); b {
		t.Fatal("90+10 = 100 fits the daily cap")
	}
	if b, _, _ := blocked(func(w http.ResponseWriter) bool { return ahrefsDailyExportBlocked(w, r, "u", "t.local", 11) }); !b {
		t.Fatal("90+11 passes the daily cap: must block")
	}
	ahrefsBumpMeter("u", "t.local", ahrefsKeyDailyExport, "Daily exports", 1, 10)
	if b, _, _ := blocked(func(w http.ResponseWriter) bool { return ahrefsDailyExportBlocked(w, r, "u", "t.local", 0) }); !b {
		t.Fatal("daily cap fully used: must block")
	}
	// unlimited (-1) never blocks
	db.Exec(`UPDATE websites SET default_limits_json='{"per_min_limit":-1,"exports_daily":-1}'`)
	db.Exec(`UPDATE user_meters SET "limit"=-1`)
	if b, _, _ := blocked(func(w http.ResponseWriter) bool { return ahrefsMinuteBlocked(w, r, "u", "t.local", hit) }); b {
		t.Fatal("-1 means unlimited")
	}
	if b, _, _ := blocked(func(w http.ResponseWriter) bool { return ahrefsDailyExportBlocked(w, r, "u", "t.local", 500) }); b {
		t.Fatal("-1 means unlimited exports")
	}
	var _ sql.DB
	_ = os.Getenv
}
