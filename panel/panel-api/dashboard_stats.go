package main

// Numbers behind the Overview page: credit hits per Indian day, and the "Needs attention" lists.

import (
	"database/sql"
	"log"
	"strconv"
	"strings"
	"sync"
	"time"
)

const usageDailyDays = 90

// usage_events rows are removed when their limit resets (often after one day) or when an admin resets a
// user. Before that they are added here, so the chart keeps its older days.
const usageDailyTable = `CREATE TABLE IF NOT EXISTS usage_daily (
	day VARCHAR(10) NOT NULL, website_id INTEGER NOT NULL, hits INTEGER NOT NULL DEFAULT 0,
	PRIMARY KEY (day, website_id))`

var foldUsageMu sync.Mutex

// istDayOfBucket turns the first 15 characters of a UTC timestamp (a ten-minute bucket, "2026-12-23T18:3")
// into its Indian date. Midnight IST is 18:30 UTC, so a bucket never spans two days.
func istDayOfBucket(bucket string) string {
	t, err := time.Parse("2006-01-02 15:04", strings.Replace(bucket, "T", " ", 1)+"0")
	if err != nil {
		return ""
	}
	return t.Add(330 * time.Minute).Format("2006-01-02")
}

// istDayStart is midnight IST of a day that many days ago, in UTC.
func istDayStart(daysAgo int) time.Time {
	now := time.Now().In(time.FixedZone("IST", 5*3600+1800))
	return time.Date(now.Year(), now.Month(), now.Day()-daysAgo, 0, 0, 0, 0, now.Location()).UTC()
}

// foldUsageEvents moves the matching rows into usage_daily in one transaction, so a hit counts exactly once.
func (s *server) foldUsageEvents(where string, args ...any) error {
	foldUsageMu.Lock()
	defer foldUsageMu.Unlock()
	if _, err := s.db.Exec(usageDailyTable); err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var last sql.NullInt64
	if err := tx.QueryRow(`SELECT MAX(id) FROM usage_events WHERE `+where, args...).Scan(&last); err != nil || !last.Valid {
		return err
	}
	where = "(" + where + ") AND id <= ?"
	args = append(append([]any{}, args...), last.Int64)
	rows, err := tx.Query(`SELECT website_id, SUBSTR(timestamp,1,15), COUNT(*) FROM usage_events WHERE `+where+` GROUP BY website_id, SUBSTR(timestamp,1,15)`, args...)
	if err != nil {
		return err
	}
	type key struct {
		day  string
		site int
	}
	sums := map[key]int{}
	for rows.Next() {
		var site, n int
		var bucket string
		if err := rows.Scan(&site, &bucket, &n); err != nil {
			rows.Close()
			return err
		}
		if day := istDayOfBucket(bucket); day != "" {
			sums[key{day, site}] += n
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for k, n := range sums {
		res, err := tx.Exec(`UPDATE usage_daily SET hits=hits+? WHERE day=? AND website_id=?`, n, k.day, k.site)
		if err != nil {
			return err
		}
		if changed, _ := res.RowsAffected(); changed == 0 {
			if _, err := tx.Exec(`INSERT INTO usage_daily (day, website_id, hits) VALUES (?,?,?)`, k.day, k.site, n); err != nil {
				return err
			}
		}
	}
	if _, err := tx.Exec(`DELETE FROM usage_events WHERE `+where, args...); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *server) trimUsageDaily() {
	if _, err := s.db.Exec(usageDailyTable); err != nil {
		log.Printf("[maintenance] usage_daily: %v", err)
		return
	}
	_, _ = s.db.Exec(`DELETE FROM usage_daily WHERE day < ?`, istDay(usageDailyDays-1))
}

// creditHits counts credit hits for the last N Indian days, oldest first; the last entry is today.
func (s *server) creditHits(op operator, days int) []map[string]any {
	scope, scopeArgs := s.scope(op, "website_id")
	byDay := map[string]int{}
	add := func(query string, dayOf func(string) string, args ...any) {
		rows, err := s.db.Query(query, args...)
		if err != nil {
			log.Printf("[dashboard] credit hits: %v", err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			var n int
			if rows.Scan(&key, &n) == nil {
				byDay[dayOf(key)] += n
			}
		}
	}
	add(`SELECT SUBSTR(timestamp,1,15), COUNT(*) FROM usage_events WHERE timestamp >= ? AND `+scope+` GROUP BY SUBSTR(timestamp,1,15)`,
		istDayOfBucket, append([]any{istDayStart(days - 1).Format(time.RFC3339)}, scopeArgs...)...)
	add(`SELECT day, SUM(hits) FROM usage_daily WHERE day >= ? AND `+scope+` GROUP BY day`,
		func(day string) string { return day }, append([]any{istDay(days - 1)}, scopeArgs...)...)
	out := []map[string]any{}
	for i := days - 1; i >= 0; i-- {
		out = append(out, map[string]any{"day": istDay(i), "hits": byDay[istDay(i)]})
	}
	return out
}

// accountHealth is what the panel knows about one saved login.
type accountHealth struct {
	State  string // "ok", "no_cookie", "login_failed"
	Reason string
	At     string
}

type logoutMark struct{ reason, at string }

func accountMarkKey(websiteID int, name string) string {
	return strconv.Itoa(websiteID) + "|" + strings.ToLower(strings.TrimSpace(name))
}

// isLoginFailure tells a dead login apart from a switch for another cause (limit, busy tool, manual).
func isLoginFailure(reason string) bool {
	low := strings.ToLower(reason)
	for _, other := range []string{"limit", "busy", "maintenance", "cooldown", "manual", "external", "suspicious", "user_logout", "logout_query", "ahrefs opened"} {
		if strings.Contains(low, other) {
			return false
		}
	}
	for _, dead := range []string{"logout", "logged", "login", "session", "expired", "auth", "forbidden", "watchdog", "client_side_detection"} {
		if strings.Contains(low, dead) {
			return true
		}
	}
	return false
}

// loginFailures is the newest login failure per account the tools reported (kept 48 hours).
func (s *server) loginFailures(op operator) map[string]logoutMark {
	out := map[string]logoutMark{}
	scope, args := s.scope(op, "website_id")
	rows, err := s.db.Query(`SELECT website_id, account_name, reason, MAX(created_at) FROM logout_events WHERE `+scope+` GROUP BY website_id, account_name, reason`, args...)
	if err != nil {
		log.Printf("[dashboard] login failures: %v", err)
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var site int
		var name, reason, at string
		if rows.Scan(&site, &name, &reason, &at) != nil || !isLoginFailure(reason) {
			continue
		}
		key := accountMarkKey(site, name)
		if at > out[key].at {
			out[key] = logoutMark{reason, at}
		}
	}
	return out
}

// healthOf compares the newest failure with the cookie's save time: a cookie saved later clears it.
func healthOf(hasCookie bool, cookieAt string, mark logoutMark) accountHealth {
	if !hasCookie {
		return accountHealth{State: "no_cookie"}
	}
	if mark.at == "" {
		return accountHealth{State: "ok"}
	}
	failed, err := time.Parse(time.RFC3339, mark.at)
	saved, savedErr := time.Parse(time.RFC3339, strings.TrimSpace(cookieAt))
	if err != nil || (savedErr == nil && !failed.After(saved)) {
		return accountHealth{State: "ok"}
	}
	return accountHealth{State: "login_failed", Reason: mark.reason, At: mark.at}
}

// noteAccountSignedIn remembers that the site just confirmed this account's login, for it and for the
// accounts that share its cookie. An older failure report is then out of date.
func (s *server) noteAccountSignedIn(accountID int) {
	if accountID <= 0 {
		return
	}
	s.ensureCookieLinks()
	ids := []int{accountID}
	rows, err := s.db.Query(`SELECT follower_account_id FROM account_cookie_links WHERE source_account_id=?`, accountID)
	if err == nil {
		for rows.Next() {
			var id int
			if rows.Scan(&id) == nil {
				ids = append(ids, id)
			}
		}
		rows.Close()
	}
	now := time.Now().UTC().Format(time.RFC3339)
	for _, id := range ids {
		_, _ = s.db.Exec(`DELETE FROM account_session_ok WHERE account_id=?`, id)
		_, _ = s.db.Exec(`INSERT INTO account_session_ok (account_id, ok_at) VALUES (?,?)`, id, now)
	}
}

func (s *server) signedInAt() map[int]string {
	out := map[int]string{}
	rows, err := s.db.Query(`SELECT account_id, ok_at FROM account_session_ok`)
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var id int
		var at string
		if rows.Scan(&id, &at) == nil {
			out[id] = at
		}
	}
	return out
}

const attentionItems = 5

func (s *server) attention(op operator) map[string]any {
	type list struct {
		Count int              `json:"count"`
		Items []map[string]any `json:"items"`
	}
	put := func(l *list, item map[string]any) {
		l.Count++
		if len(l.Items) < attentionItems {
			l.Items = append(l.Items, item)
		}
	}
	each := func(what, query string, args []any, scan func(*sql.Rows) error) {
		rows, err := s.db.Query(query, args...)
		if err != nil {
			log.Printf("[dashboard] %s: %v", what, err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			if err := scan(rows); err != nil {
				log.Printf("[dashboard] %s: %v", what, err)
			}
		}
	}
	cookies, limits, expiring := &list{Items: []map[string]any{}}, &list{Items: []map[string]any{}}, &list{Items: []map[string]any{}}

	marks, confirmed := s.loginFailures(op), s.signedInAt()
	scope, args := s.scope(op, "a.website_id")
	each("accounts", `SELECT a.id, a.website_id, a.name, w.name, a.status, COALESCE(a.cookie_updated_at,''),
		CASE WHEN TRIM(COALESCE(a.cookie,''))='' THEN 0 ELSE 1 END
		FROM accounts a JOIN websites w ON w.id=a.website_id
		WHERE COALESCE(w.kind,'') <> 'recloud' AND a.status IN ('active','logged_out') AND `+scope+` ORDER BY w.name, a.name`, args, func(rows *sql.Rows) error {
		var id, site, has int
		var name, website, status, cookieAt string
		if err := rows.Scan(&id, &site, &name, &website, &status, &cookieAt, &has); err != nil {
			return err
		}
		health := healthOf(has == 1, max(cookieAt, confirmed[id]), marks[accountMarkKey(site, name)])
		if health.State == "ok" && status == "logged_out" {
			health.State = "login_failed"
		}
		if health.State != "ok" {
			put(cookies, map[string]any{"id": id, "name": name, "website_name": website, "health": health.State})
		}
		return nil
	})

	scope, args = s.scope(op, "u.website_id")
	// a limit of -1 is unlimited and 0 is switched off, neither needs attention
	each("limits", `SELECT u.username, w.name, m.used, m."limit" FROM user_meters m
		JOIN panel_users u ON u.id=m.user_id JOIN websites w ON w.id=u.website_id
		WHERE m."limit" > 0 AND m.used >= m."limit" AND m."key" <> 'per_min_limit' AND `+scope+` ORDER BY u.username, w.name`, args, func(rows *sql.Rows) error {
		var username, website string
		var used, limit int
		if err := rows.Scan(&username, &website, &used, &limit); err != nil {
			return err
		}
		put(limits, map[string]any{"username": username, "tool_name": website, "used": used, "limit": limit})
		return nil
	})

	each("expiring", `SELECT u.username, w.name, u.custom_limit_expire_at FROM panel_users u JOIN websites w ON w.id=u.website_id
		WHERE COALESCE(u.custom_limit_expire_at,'') >= ? AND SUBSTR(u.custom_limit_expire_at,1,10) <= ? AND `+scope+` ORDER BY u.custom_limit_expire_at, u.username`,
		append([]any{istDay(0), istDay(-3)}, args...), func(rows *sql.Rows) error {
			var username, website, on string
			if err := rows.Scan(&username, &website, &on); err != nil {
				return err
			}
			put(expiring, map[string]any{"username": username, "tool_name": website, "expires_on": on[:min(10, len(on))]})
			return nil
		})
	return map[string]any{"cookies": cookies, "limits": limits, "expiring": expiring}
}
