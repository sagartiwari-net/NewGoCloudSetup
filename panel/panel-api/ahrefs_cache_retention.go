package main

// Request logs (cache_events, one row per request) are kept for today and yesterday only. Before a row is
// removed it is added to cache_daily (one row per day, website, user, report and source), so Overview,
// Reports and Users keep 90 days of numbers without the database filling up with single requests.

import (
	"database/sql"
	"log"
	"net/http"
	"strings"
	"time"
)

const cacheDailyDays = 90

const cacheDailyMySQL = `CREATE TABLE IF NOT EXISTS cache_daily (
	day VARCHAR(10) NOT NULL, website_id INT NOT NULL DEFAULT 0, username VARCHAR(190) NOT NULL DEFAULT '',
	class VARCHAR(32) NOT NULL DEFAULT '', endpoint VARCHAR(190) NOT NULL DEFAULT '', source VARCHAR(16) NOT NULL, n INT NOT NULL)`

const cacheDailySQLite = `CREATE TABLE IF NOT EXISTS cache_daily (
	day TEXT NOT NULL, website_id INTEGER NOT NULL DEFAULT 0, username TEXT NOT NULL DEFAULT '',
	class TEXT NOT NULL DEFAULT '', endpoint TEXT NOT NULL DEFAULT '', source TEXT NOT NULL, n INTEGER NOT NULL)`

// page-shell / settings calls carry no cache class and no cache tag; they never count
const cacheCounted = `NOT (class = '' AND tag = '')`

// cacheAll is every counted request: the recent ones row by row plus the older daily totals.
const cacheAll = `(SELECT day, website_id, username, class, endpoint, source, 1 AS n FROM cache_events WHERE ` + cacheCounted + `
	UNION ALL SELECT day, website_id, username, class, endpoint, source, n FROM cache_daily) AS t`

func istDay(daysAgo int) string {
	return time.Now().In(time.FixedZone("IST", 5*3600+1800)).AddDate(0, 0, -daysAgo).Format("2006-01-02")
}

// cacheRange turns the days filter into the first and last day (IST): "yesterday", or the last N days
// ending today (1 = today).
func cacheRange(r *http.Request, fallback, max int) (from, to string, days int) {
	if r.URL.Query().Get("days") == "yesterday" {
		return istDay(1), istDay(1), 1
	}
	days = queryInt(r, "days")
	if days < 1 || days > max {
		days = fallback
	}
	return istDay(days - 1), istDay(0), days
}

func (s *server) ensureCacheTables() error {
	if err := ensureCacheEventsTable(s.db); err != nil {
		return err
	}
	if _, err := s.db.Exec(cacheDailyMySQL); err != nil {
		if _, err = s.db.Exec(cacheDailySQLite); err != nil {
			return err
		}
	}
	_, _ = s.db.Exec(`CREATE INDEX idx_cache_daily_day ON cache_daily (day, website_id)`) // "already exists" is fine
	return nil
}

// foldCacheEvents moves the matching log rows into cache_daily in one transaction, so a request is counted
// exactly once, and returns how many rows left the log.
func foldCacheEvents(db *sql.DB, where string, args []any) (int64, error) {
	tx, err := db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var last sql.NullInt64
	if err := tx.QueryRow(`SELECT MAX(id) FROM cache_events WHERE `+where, args...).Scan(&last); err != nil || !last.Valid {
		return 0, err
	}
	where = "(" + where + ") AND id <= ?" // rows the proxy writes while this runs stay in the log
	args = append(append([]any{}, args...), last.Int64)
	if _, err := tx.Exec(`INSERT INTO cache_daily (day, website_id, username, class, endpoint, source, n)
		SELECT day, website_id, username, class, endpoint, source, COUNT(*) FROM cache_events
		WHERE `+where+` AND `+cacheCounted+` GROUP BY day, website_id, username, class, endpoint, source`, args...); err != nil {
		return 0, err
	}
	res, err := tx.Exec(`DELETE FROM cache_events WHERE `+where, args...)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, tx.Commit()
}

// compactCacheEvents runs with the panel's other cleanup.
func (s *server) compactCacheEvents() {
	if err := s.ensureCacheTables(); err != nil {
		log.Printf("[maintenance] cache tables: %v", err)
		return
	}
	if _, err := foldCacheEvents(s.db, "day < ?", []any{istDay(1)}); err != nil {
		log.Printf("[maintenance] cache log cleanup: %v", err)
	}
	if _, err := s.db.Exec(`DELETE FROM cache_daily WHERE day < ?`, istDay(cacheDailyDays-1)); err != nil {
		log.Printf("[maintenance] cache totals cleanup: %v", err)
	}
}

// POST /api/ahrefs-cache/logs/clear {website_id, username} — empties the request log (0 / "" = all).
// The users' names are also taken off the daily totals, so the Users list empties too; the numbers stay, and
// Overview and Reports do not change.
func (s *server) clearAhrefsCacheLogs(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	var body struct {
		WebsiteID int    `json:"website_id"`
		Username  string `json:"username"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	if err := s.ensureCacheTables(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	where, args := "1=1", []any{}
	if body.WebsiteID > 0 {
		where += " AND website_id = ?"
		args = append(args, body.WebsiteID)
	}
	if u := strings.TrimSpace(body.Username); u != "" {
		where += " AND username = ?"
		args = append(args, u)
	}
	n, err := foldCacheEvents(s.db, where, args)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if _, err := s.db.Exec(`UPDATE cache_daily SET username = '' WHERE `+where, args...); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"cleared": n})
}

// GET /api/ahrefs-cache/users?days=&websiteId=&query=&page=&pageSize= — every user's totals, busiest first.
func (s *server) ahrefsCacheUsers(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	if err := s.ensureCacheTables(); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	from, to, _ := cacheRange(r, 30, cacheDailyDays)
	page, size, q := pageQuery(r)
	where, args := s.analyticsScope(op, r, "website_id")
	where += " AND day >= ? AND day <= ? AND username <> ''" // '' = cleared
	args = append(args, from, to)
	if q != "" {
		where += " AND username LIKE ?"
		args = append(args, "%"+q+"%")
	}
	var total int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM (SELECT username FROM `+cacheAll+` WHERE `+where+` GROUP BY username) AS u`, args...).Scan(&total); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	page = clampPage(page, size, total)
	rows, err := s.db.Query(`SELECT username, SUM(n), SUM(CASE WHEN source='cache' THEN n ELSE 0 END),
		SUM(CASE WHEN source='mixed' THEN n ELSE 0 END) FROM `+cacheAll+` WHERE `+where+`
		GROUP BY username ORDER BY SUM(n) DESC, username LIMIT ? OFFSET ?`, append(args, size, (page-1)*size)...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var u string
		var all, cache, mixed int
		if rows.Scan(&u, &all, &cache, &mixed) == nil {
			items = append(items, map[string]any{"name": u, "total": all, "cache": cache, "mixed": mixed, "official": all - cache - mixed})
		}
	}
	s.writePage(w, page, size, total, items)
}
