package main

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/go-sql-driver/mysql"
)

// Set CACHE_EVENTS_MYSQL_DSN to a throwaway database to check the server dialect.
func TestCacheEventsMySQL(t *testing.T) {
	dsn := os.Getenv("CACHE_EVENTS_MYSQL_DSN")
	if dsn == "" {
		t.Skip("no MySQL")
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.Exec(`DROP TABLE IF EXISTS cache_events`)
	defer db.Exec(`DROP TABLE cache_events`)
	for i := 0; i < 2; i++ { // second run must be harmless
		if err := ensureCacheEventsTable(db); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO cache_events (ts, day, website_id, username, class, source, tag, status, endpoint, target) VALUES (?,?,?,?,?,?,?,?,?,?)`,
		"2026-12-16T00:00:00Z", "2026-12-16", 1, "u", "domain", "cache", "HIT", 200, "seGetMetrics", "a.com"); err != nil {
		t.Fatal(err)
	}
	var u, last string
	var total, c, o, m int
	err = db.QueryRow(`SELECT username, COUNT(*), SUM(source='cache'), SUM(source='official'), SUM(source='mixed'), MAX(ts) FROM cache_events WHERE day >= ? GROUP BY username ORDER BY MAX(id) DESC LIMIT 5`, "2026-12-01").Scan(&u, &total, &c, &o, &m, &last)
	if err != nil || total != 1 || c != 1 {
		t.Fatalf("group query: %v total=%d cache=%d", err, total, c)
	}
}
