package main

import (
	"path/filepath"
	"testing"
	"time"
)

func TestFoldUsageLogKeepsEveryRequestOnce(t *testing.T) {
	cfg := config{SQLitePath: filepath.Join(t.TempDir(), "t.db"), Timezone: "Asia/Kolkata", DevAuth: true}
	db, driver, err := openDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate(db, driver); err != nil {
		t.Fatal(err)
	}
	s := &server{cfg: cfg, db: db, driver: driver}
	add := func(reseller, hit, status, credits int, at time.Time) {
		if _, err := db.Exec(`INSERT INTO ahrefs_bar_usage_log (reseller_id, cache_hit, status_code, credits, created_at) VALUES (?,?,?,?,?)`,
			reseller, hit, status, credits, s.dbTime(at)); err != nil {
			t.Fatal(err)
		}
	}
	// 18:29 UTC and 18:30 UTC are two different Indian days
	before := time.Date(2026, 12, 20, 18, 29, 59, 0, time.UTC)
	after := time.Date(2026, 12, 20, 18, 30, 0, 0, time.UTC)
	add(1, 1, 200, 0, before)
	add(1, 0, 200, 1, before)
	add(1, 0, 429, 0, before)
	add(1, 0, 0, 0, before)
	add(2, 1, 200, 0, after)
	cut := s.dbTime(after.Add(time.Hour))
	if n, err := s.foldUsageLog(cut); err != nil || n != 5 {
		t.Fatalf("fold n=%d err=%v", n, err)
	}
	add(1, 1, 200, 0, before) // same day again adds to the row
	add(1, 1, 200, 0, after.Add(2*time.Hour))
	if n, err := s.foldUsageLog(cut); err != nil || n != 1 {
		t.Fatalf("second fold n=%d err=%v", n, err)
	}
	if n, err := s.foldUsageLog(cut); err != nil || n != 0 {
		t.Fatalf("empty fold n=%d err=%v", n, err)
	}
	check := func(day string, reseller int, want [4]int) {
		var got [4]int
		if err := db.QueryRow(`SELECT cache_hits, official, errors, credits FROM ahrefs_bar_usage_totals WHERE day_ist=? AND reseller_id=?`, day, reseller).
			Scan(&got[0], &got[1], &got[2], &got[3]); err != nil || got != want {
			t.Fatalf("%s/%d got %v want %v err=%v", day, reseller, got, want, err)
		}
	}
	check("2026-12-20", 1, [4]int{2, 1, 2, 1})
	check("2026-12-21", 2, [4]int{1, 0, 0, 0})
	var left int
	_ = db.QueryRow(`SELECT COUNT(*) FROM ahrefs_bar_usage_log`).Scan(&left)
	if left != 1 {
		t.Fatalf("recent row should stay in the log, left=%d", left)
	}
}
