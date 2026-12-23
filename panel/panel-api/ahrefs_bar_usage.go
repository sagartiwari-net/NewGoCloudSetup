package main

import (
	"database/sql"
	"log"
	"net/http"
)

// Same table as ahrefs/server/usage_totals.go: bar-api moves log rows older than 24 hours into it.
const barTotalsTable = `CREATE TABLE IF NOT EXISTS ahrefs_bar_usage_totals (
  day_ist      VARCHAR(10) NOT NULL,
  reseller_id  INTEGER NOT NULL,
  cache_hits   INTEGER NOT NULL DEFAULT 0,
  official     INTEGER NOT NULL DEFAULT 0,
  errors       INTEGER NOT NULL DEFAULT 0,
  credits      INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day_ist, reseller_id)
)`

const barTotalsDays = 90

type barCounts struct {
	Total    int `json:"total"`
	Cache    int `json:"cache"`
	Official int `json:"official"`
	Errors   int `json:"errors"`
	Credits  int `json:"credits"`
}

func (c *barCounts) add(o barCounts) {
	c.Cache += o.Cache
	c.Official += o.Official
	c.Errors += o.Errors
	c.Credits += o.Credits
	c.Total += o.Cache + o.Official + o.Errors
}

// ahrefsBarUsage sums the days asked for (?days=1|yesterday|7|30|90, Indian days) from the live log and
// the daily totals. Failed requests showed no data, so the cache share leaves them out.
func (s *server) ahrefsBarUsage(where string, args []any, r *http.Request) map[string]any {
	from, to, days := cacheRange(r, 1, barTotalsDays)
	last := 0
	if to != istDay(0) {
		last = 1
	}
	byDay := map[string]barCounts{}
	collect := func(dayOf func(string) string, query string, queryArgs ...any) {
		rows, err := s.db.Query(query, queryArgs...)
		if err != nil {
			log.Printf("[ahrefs-bar] usage: %v", err)
			return
		}
		defer rows.Close()
		for rows.Next() {
			var key string
			var c barCounts
			if err := rows.Scan(&key, &c.Cache, &c.Official, &c.Errors, &c.Credits); err != nil {
				log.Printf("[ahrefs-bar] usage: %v", err)
				continue
			}
			sum := byDay[dayOf(key)]
			sum.add(c)
			byDay[dayOf(key)] = sum
		}
	}
	const wall = "2006-01-02 15:04:05" // bar-api writes DATETIME in UTC
	logArgs := append(append([]any{}, args...), istDayStart(last+days-1).Format(wall), istDayStart(last-1).Format(wall))
	collect(istDayOfBucket, `SELECT SUBSTR(created_at,1,15),
       COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 399 AND cache_hit=1 THEN 1 ELSE 0 END),0),
       COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 399 AND cache_hit=0 THEN 1 ELSE 0 END),0),
       COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 399 THEN 0 ELSE 1 END),0),
       COALESCE(SUM(credits),0)
FROM ahrefs_bar_usage_log WHERE `+where+` AND created_at >= ? AND created_at < ? GROUP BY SUBSTR(created_at,1,15)`, logArgs...)
	collect(func(day string) string { return day }, `SELECT day_ist, SUM(cache_hits), SUM(official), SUM(errors), SUM(credits)
FROM ahrefs_bar_usage_totals WHERE `+where+` AND day_ist >= ? AND day_ist <= ? GROUP BY day_ist`,
		append(append([]any{}, args...), from, to)...)

	type dayRow struct {
		Day string `json:"day"`
		barCounts
	}
	daily := []dayRow{}
	var totals barCounts
	for i := last + days - 1; i >= last; i-- {
		row := dayRow{Day: istDay(i), barCounts: byDay[istDay(i)]}
		totals.add(row.barCounts)
		daily = append(daily, row)
	}
	var percent any // null until something was answered
	if answered := totals.Cache + totals.Official; answered > 0 {
		percent = float64(totals.Cache) * 100 / float64(answered)
	}
	// the first day there is any history for, so a short history is not mistaken for a quiet month
	var first, firstLog sql.NullString
	_ = s.db.QueryRow(`SELECT MIN(day_ist) FROM ahrefs_bar_usage_totals WHERE `+where, args...).Scan(&first)
	if !first.Valid {
		if s.db.QueryRow(`SELECT MIN(created_at) FROM ahrefs_bar_usage_log WHERE `+where, args...).Scan(&firstLog) == nil && len(firstLog.String) >= 15 {
			first.String = istDayOfBucket(firstLog.String[:15])
		}
	}
	return map[string]any{
		"days": days, "since": from, "until": to, "daily": daily, "totals": totals,
		"cache_percent": percent, "history_from": first.String,
	}
}
