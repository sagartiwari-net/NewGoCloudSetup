package main

import (
	"database/sql"
	"testing"
	"time"
)

func TestLeastLoadAccount(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		`CREATE TABLE websites (id INTEGER PRIMARY KEY)`,
		`CREATE TABLE user_agents (id INTEGER, user_agent TEXT)`,
		`CREATE TABLE proxies (id INTEGER, endpoint TEXT)`,
		`CREATE TABLE accounts (id INTEGER, website_id INTEGER, name TEXT, cookie TEXT, user_agent TEXT, user_agent_id INTEGER, proxy TEXT, proxy_id INTEGER, status TEXT, last_used_at TEXT)`,
		`CREATE TABLE live_sessions (website_id INTEGER, assigned_account_id INTEGER, expires_at TEXT)`,
		`INSERT INTO websites VALUES (1)`,
		`INSERT INTO accounts VALUES (1,1,'a','c','ua',0,'',0,'active',''),(2,1,'b','c','ua',0,'',0,'active','2026-01-01'),(3,1,'c','c','ua',0,'',0,'active','2026-01-02')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	add := func(acc int, d time.Duration) {
		db.Exec(`INSERT INTO live_sessions VALUES (1,?,?)`, acc, time.Now().Add(d).UTC().Format(time.RFC3339))
	}
	add(1, time.Hour)
	add(1, time.Hour)
	add(2, time.Hour)
	add(3, -time.Hour) // expired sessions are not load
	add(3, -time.Hour)
	pick := func(exclude int) int {
		acc, err := ahrefsLeastUsedAccount(db, 1, exclude)
		if err != nil {
			t.Fatal(err)
		}
		return acc.ID
	}
	if got := pick(0); got != 3 {
		t.Fatalf("want idle account 3, got %d", got)
	}
	if got := pick(3); got != 2 {
		t.Fatalf("switching away from 3: want 2, got %d", got)
	}
}
