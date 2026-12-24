package main

import (
	"net/http/httptest"
	"testing"
	"time"
)

func TestCreditHitsSurviveResetAndFollowIndianDays(t *testing.T) {
	db := openLimitTestDB(t)
	s := &server{db: db}
	master := operator{ID: 1, Role: "master"}
	add := func(site int, user string, at time.Time) {
		if _, err := db.Exec(`INSERT INTO usage_events (website_id, username, limit_key, limit_label, reset_days, action, target_path, amount, timestamp) VALUES (?,?,'credits','Credits',1,'a','/',1,?)`,
			site, user, at.UTC().Format(time.RFC3339)); err != nil {
			t.Fatal(err)
		}
	}
	today := istDayStart(0)
	add(1, "a", today.Add(time.Second))
	add(1, "a", today.Add(-time.Second)) // yesterday in India
	add(2, "b", today.Add(-24*time.Hour-time.Second))
	want := func(label string, d2, d1, d0 int) {
		t.Helper()
		got := s.creditHits(master, 7)
		if len(got) != 7 || got[4]["hits"] != d2 || got[5]["hits"] != d1 || got[6]["hits"] != d0 {
			t.Fatalf("%s: %v", label, got)
		}
	}
	want("live", 1, 1, 1)
	if err := s.foldUsageEvents(`website_id=? AND username=?`, 1, "a"); err != nil {
		t.Fatal(err)
	}
	want("after reset", 1, 1, 1)
	add(1, "a", today.Add(2*time.Second))
	if err := s.foldUsageEvents(`website_id=?`, 1); err != nil {
		t.Fatal(err)
	}
	want("second fold", 1, 1, 2)
	reseller := operator{ID: 77, Role: "reseller"}
	if got := s.creditHits(reseller, 7); got[6]["hits"] != 0 {
		t.Fatalf("a reseller without websites must see nothing: %v", got)
	}
}

func TestAttentionLists(t *testing.T) {
	db := openLimitTestDB(t)
	s := &server{db: db}
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	saved, later := "2026-12-20T10:00:00Z", "2026-12-20T11:00:00Z"
	for _, a := range [][3]string{{"dead", "c", saved}, {"renewed", "c", "2026-12-20T12:00:00Z"}, {"limited", "c", saved}, {"empty", " ", saved}, {"fine", "c", saved}} {
		run(`INSERT INTO accounts (website_id, name, cookie, cookie_updated_at) VALUES (1,?,?,?)`, a[0], a[1], a[2])
	}
	run(`INSERT INTO logout_events (website_id, account_name, reason, created_at) VALUES
		(1,'dead','html_failover:session_probe:logged_out',?),(1,'renewed','session_expired',?),(1,'limited','hourly_report_limit',?),(2,'fine','session_expired',?)`, later, later, later, later)
	// The site confirmed this login after the failure was reported.
	ensureAutomationTables(db)
	run(`INSERT INTO accounts (website_id, name, cookie, cookie_updated_at) VALUES (1,'confirmed','c',?)`, saved)
	run(`INSERT INTO logout_events (website_id, account_name, reason, created_at) VALUES (1,'confirmed','api_auth:Forbidden',?)`, later)
	var confirmed int
	if err := db.QueryRow(`SELECT id FROM accounts WHERE name='confirmed'`).Scan(&confirmed); err != nil {
		t.Fatal(err)
	}
	s.noteAccountSignedIn(confirmed)
	run(`DELETE FROM user_meters`)
	run(`DELETE FROM panel_users`)
	run(`INSERT INTO panel_users (id, website_id, username, status, custom_limit_expire_at) VALUES (501,1,'full','active',?),(502,1,'open','active',?),(503,1,'old','active',?)`, istDay(-3), istDay(-4), istDay(1))
	run(`INSERT INTO user_meters (user_id, "key", label, reset_days, used, "limit") VALUES (501,'credits','C',1,10,10),(502,'credits','C',1,10,-1),(503,'credits','C',1,0,0)`)
	got := s.attention(operator{ID: 1, Role: "master"})
	raw := httptest.NewRecorder()
	writeJSON(raw, 200, got)
	want := `{"cookies":{"count":2,"items":[{"health":"login_failed","id":1,"name":"dead","website_name":"Canva"},{"health":"no_cookie","id":4,"name":"empty","website_name":"Canva"}]},` +
		`"expiring":{"count":1,"items":[{"expires_on":"` + istDay(-3) + `","tool_name":"Canva","username":"full"}]},` +
		`"limits":{"count":1,"items":[{"limit":10,"tool_name":"Canva","used":10,"username":"full"}]}}`
	if body := raw.Body.String(); body != want && body != want+"\n" {
		t.Fatalf("got  %s\nwant %s", body, want)
	}
}

func TestAhrefsBarUsageAddsLogAndTotals(t *testing.T) {
	db := openLimitTestDB(t)
	s := &server{db: db}
	ensureAhrefsBarTables(db)
	add := func(reseller, hit, status int, at time.Time) {
		if _, err := db.Exec(`INSERT INTO ahrefs_bar_usage_log (reseller_id, cache_hit, status_code, credits, created_at) VALUES (?,?,?,1,?)`,
			reseller, hit, status, at.UTC().Format("2006-01-02 15:04:05")); err != nil {
			t.Fatal(err)
		}
	}
	today := istDayStart(0)
	add(1, 1, 200, today)
	add(1, 0, 200, today)
	add(1, 0, 429, today)
	add(2, 1, 200, today.Add(-time.Second))
	if _, err := db.Exec(`INSERT INTO ahrefs_bar_usage_totals VALUES (?,1,30,10,5,10),(?,1,1,1,0,1)`, istDay(1), istDay(29)); err != nil {
		t.Fatal(err)
	}
	usage := func(days, where string, args ...any) (barCounts, any) {
		out := s.ahrefsBarUsage(where, args, httptest.NewRequest("GET", "/?days="+days, nil))
		return out["totals"].(barCounts), out["cache_percent"]
	}
	if c, p := usage("1", "1=1"); c != (barCounts{3, 1, 1, 1, 3}) || p != 50.0 {
		t.Fatalf("today %+v %v", c, p)
	}
	if c, _ := usage("yesterday", "1=1"); c != (barCounts{46, 31, 10, 5, 11}) {
		t.Fatalf("yesterday %+v", c)
	}
	if c, p := usage("yesterday", "reseller_id=?", 1); c != (barCounts{45, 30, 10, 5, 10}) || p != 75.0 {
		t.Fatalf("reseller %+v %v", c, p)
	}
	if c, _ := usage("30", "1=1"); c.Total != 51 {
		t.Fatalf("30 days %+v", c)
	}
	if c, p := usage("1", "reseller_id=?", 9); c.Total != 0 || p != nil {
		t.Fatalf("empty %+v %v", c, p)
	}
}
