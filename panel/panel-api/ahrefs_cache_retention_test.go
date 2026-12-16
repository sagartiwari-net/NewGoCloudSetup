package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestCacheLogRetention(t *testing.T) {
	t.Setenv("GT4RENTS_MYSQL_PASSWORD", "")
	db := openDB(filepath.Join(t.TempDir(), "panel.db"))
	t.Cleanup(func() { _ = db.Close() })
	s := &server{db: db}
	if err := s.ensureCacheTables(); err != nil {
		t.Fatal(err)
	}
	add := func(daysAgo, website int, user, source, tag, class string) {
		if _, err := db.Exec(`INSERT INTO cache_events (ts, day, website_id, username, class, source, tag, status, endpoint) VALUES ('t',?,?,?,?,?,?,200,'ep')`,
			istDay(daysAgo), website, user, class, source, tag); err != nil {
			t.Fatal(err)
		}
	}
	for _, d := range []int{0, 1, 2, 3, 40, 95} {
		add(d, 1, "a", "cache", "HIT", "domain")
		add(d, 1, "a", "official", "MISS", "domain")
		add(d, 2, "b", "mixed", "PART", "domain")
		add(d, 1, "a", "official", "", "") // never counted
	}
	count := func(q string, args ...any) (n int) {
		if err := db.QueryRow(q, args...).Scan(&n); err != nil {
			t.Fatal(q, err)
		}
		return n
	}
	totals := func(from int) string {
		return fmt.Sprint(count(`SELECT COALESCE(SUM(n),0) FROM `+cacheAll+` WHERE day >= ?`, istDay(from)),
			count(`SELECT COALESCE(SUM(n),0) FROM `+cacheAll+` WHERE day >= ? AND source='cache'`, istDay(from)))
	}
	before := totals(89)
	s.compactCacheEvents()
	s.compactCacheEvents() // running twice must not count anything twice
	if got := totals(89); got != before {
		t.Fatalf("totals changed: %s -> %s", before, got)
	}
	if n := count(`SELECT COUNT(*) FROM cache_events`); n != 8 {
		t.Fatalf("log should hold today and yesterday only, has %d rows", n)
	}
	if n := count(`SELECT COUNT(*) FROM cache_daily WHERE day < ?`, istDay(89)); n != 0 {
		t.Fatalf("totals older than 90 days kept: %d", n)
	}
	// clearing one website's log keeps the totals and leaves the other website's log
	cleared, err := foldCacheEvents(db, "1=1 AND website_id = ?", []any{1})
	if err != nil || cleared != 6 {
		t.Fatal(cleared, err)
	}
	if got := totals(89); got != before || count(`SELECT COUNT(*) FROM cache_events`) != 2 {
		t.Fatal("clear changed totals or removed the wrong rows", got, before)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/ahrefs-cache/users", s.ahrefsCacheUsers)
	mux.HandleFunc("GET /api/ahrefs-cache/stats", s.ahrefsCacheStats)
	mux.HandleFunc("GET /api/ahrefs-cache/logs", s.ahrefsCacheLogs)
	mux.HandleFunc("POST /api/ahrefs-cache/logs/clear", s.clearAhrefsCacheLogs)
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for _, who := range []struct{ name, role string }{{"boss-t", "master"}, {"seller-t", "reseller"}} {
		res, err := db.Exec(`INSERT INTO operators (username, password_hash, role, status) VALUES (?, 'x', ?, 'active')`, who.name, who.role)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		if _, err := db.Exec(`INSERT INTO admin_sessions (token, operator_id, expires_at) VALUES (?, ?, ?)`, who.name, id, expires); err != nil {
			t.Fatal(err)
		}
	}
	get := func(token, method, path, body string) (int, map[string]any) {
		rec := callAuth(t, mux, method, path, body, token)
		out := map[string]any{}
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	check := func(path string, want ...any) {
		code, out := get("boss-t", "GET", path, "")
		if code != 200 {
			t.Fatal(path, code, out)
		}
		items, _ := out["items"].([]any)
		if fmt.Sprint(out["total"], len(items)) != fmt.Sprint(want...) {
			t.Fatalf("%s: total %v items %v, want %v", path, out["total"], items, want)
		}
	}
	check("/api/ahrefs-cache/users?days=90&page=1&pageSize=10", 2, 2)
	check("/api/ahrefs-cache/users?days=90&page=1&pageSize=10&query=b", 1, 1)
	check("/api/ahrefs-cache/logs?group=user&days=2&page=1&pageSize=10", 1, 1) // only website 2 still has rows
	check("/api/ahrefs-cache/logs?days=2&page=1&pageSize=10&username=b", 2, 2)
	check("/api/ahrefs-cache/logs?days=yesterday&page=1&pageSize=10", 1, 1)
	for days, want := range map[string]int{"1": 3, "yesterday": 3, "7": 12, "90": 15} {
		_, out := get("boss-t", "GET", "/api/ahrefs-cache/stats?days="+days, "")
		tot, _ := out["totals"].(map[string]any)
		if tot == nil || fmt.Sprint(tot["total"]) != fmt.Sprint(want) {
			t.Fatalf("days %s: %v want %d", days, out, want)
		}
	}
	if code, _ := get("seller-t", "POST", "/api/ahrefs-cache/logs/clear", `{}`); code != 403 {
		t.Fatal("reseller cleared logs", code)
	}
	if _, out := get("seller-t", "GET", "/api/ahrefs-cache/users?days=90&page=1&pageSize=10", ""); fmt.Sprint(out["total"]) != "0" {
		t.Fatal("reseller sees other websites", out)
	}
	if code, out := get("boss-t", "POST", "/api/ahrefs-cache/logs/clear", `{"website_id":2,"username":"b"}`); code != 200 || fmt.Sprint(out["cleared"]) != "2" {
		t.Fatal(code, out)
	}
	if got := totals(89); got != before {
		t.Fatal("clear changed totals", got, before)
	}
	check("/api/ahrefs-cache/users?days=90&page=1&pageSize=10", 1, 1) // b left the list
	check("/api/ahrefs-cache/users?days=90&page=1&pageSize=10&query=b", 0, 0)
	if code, out := get("boss-t", "POST", "/api/ahrefs-cache/logs/clear", `{}`); code != 200 {
		t.Fatal(code, out)
	}
	check("/api/ahrefs-cache/users?days=90&page=1&pageSize=10", 0, 0)
	if got := totals(89); got != before {
		t.Fatal("clearing everything changed totals", got, before)
	}
}
