package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"os"
	"time"
)

// proxyCacheNow asks the Ahrefs proxy (same machine) what its disk cache holds right now.
func proxyCacheNow() map[string]any {
	url := os.Getenv("AHREFS_PROXY_STATS_URL")
	if url == "" {
		url = "http://127.0.0.1:5391/api/disk-cache-stats"
	}
	c := http.Client{Timeout: 2 * time.Second}
	resp, err := c.Get(url)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var out map[string]any
	if json.NewDecoder(resp.Body).Decode(&out) != nil {
		return nil
	}
	return out
}

// GET /api/ahrefs-cache/stats?days=30&websiteId=
// Reads cache_events (written by the Ahrefs proxy): how many requests were answered from the cache and how
// many went to the official Ahrefs site, per day, per cache class, per endpoint and per user.
func (s *server) ahrefsCacheStats(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	_ = ensureCacheEventsTable(s.db)
	days := queryInt(r, "days")
	if days < 1 || days > 365 {
		days = 30
	}
	ist := time.FixedZone("IST", 5*3600+1800)
	since := time.Now().In(ist).AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	where, args := s.analyticsScope(op, r, "website_id")
	where += " AND day >= ?"
	args = append(args, since)
	// page-shell / settings calls (tkGet*, agent*, ...) carry no cache class and no cache tag: they are never cacheable,
	// so they are counted separately and kept out of the cache share.
	where += " AND NOT (class = '' AND tag = '')"

	type counts struct {
		Cache    int `json:"cache"`
		Official int `json:"official"`
		Mixed    int `json:"mixed"`
		Total    int `json:"total"`
	}
	add := func(c *counts, source string, n int) {
		switch source {
		case "cache":
			c.Cache += n
		case "mixed":
			c.Mixed += n
		default:
			c.Official += n
		}
		c.Total += n
	}
	query := func(group string) (map[string]*counts, []string) {
		out := map[string]*counts{}
		order := []string{}
		rows, err := s.db.Query(`SELECT `+group+`, source, COUNT(*) FROM cache_events WHERE `+where+` GROUP BY `+group+`, source ORDER BY `+group, args...)
		if err != nil {
			return out, order
		}
		defer rows.Close()
		for rows.Next() {
			var key, source string
			var n int
			if rows.Scan(&key, &source, &n) != nil {
				continue
			}
			c, found := out[key]
			if !found {
				c = &counts{}
				out[key] = c
				order = append(order, key)
			}
			add(c, source, n)
		}
		return out, order
	}

	type dayRow struct {
		Day string `json:"day"`
		counts
	}
	byDay, dayOrder := query("day")
	var daily []dayRow
	var totals counts
	for i := days - 1; i >= 0; i-- { // fill empty days so the chart has no gaps
		d := time.Now().In(ist).AddDate(0, 0, -i).Format("2006-01-02")
		row := dayRow{Day: d}
		if c, found := byDay[d]; found {
			row.counts = *c
		}
		totals.Cache += row.Cache
		totals.Official += row.Official
		totals.Mixed += row.Mixed
		totals.Total += row.Total
		daily = append(daily, row)
	}
	_ = dayOrder

	list := func(group string, limit int) []map[string]any {
		m, order := query(group)
		// sort by total, biggest first
		for i := 0; i < len(order); i++ {
			for j := i + 1; j < len(order); j++ {
				if m[order[j]].Total > m[order[i]].Total {
					order[i], order[j] = order[j], order[i]
				}
			}
		}
		if len(order) > limit {
			order = order[:limit]
		}
		out := []map[string]any{}
		for _, k := range order {
			c := m[k]
			out = append(out, map[string]any{"name": k, "cache": c.Cache, "official": c.Official, "mixed": c.Mixed, "total": c.Total})
		}
		return out
	}
	pct := 0.0
	if totals.Total > 0 {
		pct = float64(totals.Cache) * 100 / float64(totals.Total)
	}
	evSites := []int{}
	if rows, err := s.db.Query(`SELECT DISTINCT website_id FROM cache_events WHERE website_id > 0`); err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				evSites = append(evSites, id)
			}
		}
		rows.Close()
	}
	writeJSON(w, 200, map[string]any{
		"cache_now": proxyCacheNow(), "event_websites": evSites,
		"days": days, "since": since, "daily": daily, "totals": totals, "cache_percent": pct,
		"by_class": list("class", 10), "by_endpoint": list("endpoint", 15), "by_user": list("username", 15),
	})
}

// GET /api/ahrefs-cache/logs?days=&websiteId=&username=&source=&q=&limit=&offset=
// One row per data request: who, what they looked up, which report, and where the answer came from.
func (s *server) ahrefsCacheLogs(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	_ = ensureCacheEventsTable(s.db)
	days := queryInt(r, "days")
	if days < 1 || days > 365 {
		days = 7
	}
	ist := time.FixedZone("IST", 5*3600+1800)
	since := time.Now().In(ist).AddDate(0, 0, -(days - 1)).Format("2006-01-02")
	where, args := s.analyticsScope(op, r, "website_id")
	where += " AND day >= ?"
	args = append(args, since)
	if u := r.URL.Query().Get("username"); u != "" {
		where += " AND username LIKE ?"
		args = append(args, "%"+u+"%")
	}
	if src := r.URL.Query().Get("source"); src == "cache" || src == "official" || src == "mixed" {
		where += " AND source = ?"
		args = append(args, src)
	}
	if q := r.URL.Query().Get("q"); q != "" {
		where += " AND (target LIKE ? OR endpoint LIKE ?)"
		args = append(args, "%"+q+"%", "%"+q+"%")
	}
	limit := queryInt(r, "limit")
	if limit < 1 || limit > 200 {
		limit = 50
	}
	offset := queryInt(r, "offset")
	if offset < 0 {
		offset = 0
	}
	if r.URL.Query().Get("group") == "user" {
		// one row per user: totals and last activity; the panel opens that user's detail log on click
		urows, err := s.db.Query(`SELECT username, COUNT(*), SUM(source='cache'), SUM(source='official'), SUM(source='mixed'), MAX(ts) FROM cache_events WHERE `+where+` GROUP BY username ORDER BY MAX(id) DESC LIMIT 500`, args...)
		users := []map[string]any{}
		if err == nil {
			defer urows.Close()
			for urows.Next() {
				var u, last string
				var total, c, o, m int
				if urows.Scan(&u, &total, &c, &o, &m, &last) != nil {
					continue
				}
				users = append(users, map[string]any{"username": u, "total": total, "cache": c, "official": o, "mixed": m, "last": last})
			}
		}
		writeJSON(w, 200, map[string]any{"users": users})
		return
	}
	var total int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM cache_events WHERE `+where, args...).Scan(&total)
	rows, err := s.db.Query(`SELECT ts, username, class, source, tag, status, endpoint, target FROM cache_events WHERE `+where+` ORDER BY id DESC LIMIT ? OFFSET ?`, append(args, limit, offset)...)
	out := []map[string]any{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var ts, user, class, source, tag, endpoint, target string
			var status int
			if rows.Scan(&ts, &user, &class, &source, &tag, &status, &endpoint, &target) != nil {
				continue
			}
			out = append(out, map[string]any{"ts": ts, "username": user, "class": class, "source": source, "tag": tag, "status": status, "endpoint": endpoint, "target": target})
		}
	}
	writeJSON(w, 200, map[string]any{"total": total, "rows": out})
}

// cache_events in both dialects: the server panel is MySQL, the local sandbox SQLite. The index is created
// separately because neither accepts the other's form; "already exists" errors are expected and ignored.
const cacheEventsMySQL = `CREATE TABLE IF NOT EXISTS cache_events (
	id BIGINT PRIMARY KEY AUTO_INCREMENT, ts VARCHAR(40) NOT NULL, day VARCHAR(10) NOT NULL, website_id INT NOT NULL DEFAULT 0,
	username VARCHAR(190) NOT NULL DEFAULT '', class VARCHAR(32) NOT NULL DEFAULT '', source VARCHAR(16) NOT NULL, tag VARCHAR(32) NOT NULL DEFAULT '',
	status INT NOT NULL DEFAULT 0, endpoint VARCHAR(190) NOT NULL DEFAULT '', target VARCHAR(255) NOT NULL DEFAULT '')`

const cacheEventsSQLite = `CREATE TABLE IF NOT EXISTS cache_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT, ts TEXT NOT NULL, day TEXT NOT NULL, website_id INTEGER NOT NULL DEFAULT 0,
	username TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', source TEXT NOT NULL, tag TEXT NOT NULL DEFAULT '',
	status INTEGER NOT NULL DEFAULT 0, endpoint TEXT NOT NULL DEFAULT '', target TEXT NOT NULL DEFAULT '')`

func ensureCacheEventsTable(db *sql.DB) error {
	if _, err := db.Exec(cacheEventsMySQL); err != nil {
		if _, err = db.Exec(cacheEventsSQLite); err != nil {
			return err
		}
	}
	_, _ = db.Exec(`ALTER TABLE cache_events ADD COLUMN target VARCHAR(255) NOT NULL DEFAULT ''`) // older table
	_, _ = db.Exec(`CREATE INDEX idx_cache_events_day ON cache_events (day, website_id)`)
	return nil
}
