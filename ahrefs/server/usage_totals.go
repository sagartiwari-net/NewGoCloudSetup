package main

import (
	"database/sql"
	"strings"
	"time"
)

// The request log is kept for 24 hours. Before a row is removed it is added to ahrefs_bar_usage_totals
// (one row per Indian day and reseller), so the panel can show how much the cache saved over 90 days.
// The panel reads log + totals, so a request must be in exactly one of the two.
const (
	usageTotalsDays  = 90
	usageTotalsTable = `CREATE TABLE IF NOT EXISTS ahrefs_bar_usage_totals (
  day_ist      VARCHAR(10) NOT NULL,
  reseller_id  INTEGER NOT NULL,
  cache_hits   INTEGER NOT NULL DEFAULT 0,
  official     INTEGER NOT NULL DEFAULT 0,
  errors       INTEGER NOT NULL DEFAULT 0,
  credits      INTEGER NOT NULL DEFAULT 0,
  PRIMARY KEY (day_ist, reseller_id)
)`
)

// usageSplit sorts every log row into one of three groups. A failed request (blocked, limit reached,
// Ahrefs error, no answer) showed no data, so it is neither cache nor official. The panel uses the same.
const usageSplit = `
       COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 399 AND cache_hit=1 THEN 1 ELSE 0 END),0),
       COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 399 AND cache_hit=0 THEN 1 ELSE 0 END),0),
       COALESCE(SUM(CASE WHEN status_code BETWEEN 200 AND 399 THEN 0 ELSE 1 END),0),
       COALESCE(SUM(credits),0)`

// istDayOfBucket turns the first 15 characters of a UTC timestamp (a ten-minute bucket) into its Indian
// date. Midnight IST is 18:30 UTC, so a bucket never spans two days.
func istDayOfBucket(bucket string) (string, error) {
	t, err := time.Parse("2006-01-02 15:04", strings.Replace(bucket, "T", " ", 1)+"0")
	if err != nil {
		return "", err
	}
	return t.Add(330 * time.Minute).Format("2006-01-02"), nil
}

// foldUsageLog moves log rows older than cut into the totals in one transaction.
func (s *server) foldUsageLog(cut string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var last sql.NullInt64
	if err := tx.QueryRow(`SELECT MAX(id) FROM ahrefs_bar_usage_log WHERE created_at < ?`, cut).Scan(&last); err != nil || !last.Valid {
		return 0, err
	}
	rows, err := tx.Query(`SELECT reseller_id, SUBSTR(created_at,1,15),`+usageSplit+`
FROM ahrefs_bar_usage_log WHERE created_at < ? AND id <= ? GROUP BY reseller_id, SUBSTR(created_at,1,15)`, cut, last.Int64)
	if err != nil {
		return 0, err
	}
	type key struct {
		day      string
		reseller int
	}
	sums := map[key][4]int64{}
	for rows.Next() {
		var k key
		var bucket string
		var n [4]int64
		if err := rows.Scan(&k.reseller, &bucket, &n[0], &n[1], &n[2], &n[3]); err != nil {
			rows.Close()
			return 0, err
		}
		if k.day, err = istDayOfBucket(bucket); err != nil {
			rows.Close()
			return 0, err
		}
		sum := sums[k]
		for i := range n {
			sum[i] += n[i]
		}
		sums[k] = sum
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for k, n := range sums {
		res, err := tx.Exec(`UPDATE ahrefs_bar_usage_totals SET cache_hits=cache_hits+?, official=official+?, errors=errors+?, credits=credits+?
WHERE day_ist=? AND reseller_id=?`, n[0], n[1], n[2], n[3], k.day, k.reseller)
		if err != nil {
			return 0, err
		}
		if changed, _ := res.RowsAffected(); changed == 0 {
			if _, err := tx.Exec(`INSERT INTO ahrefs_bar_usage_totals (day_ist, reseller_id, cache_hits, official, errors, credits)
VALUES (?, ?, ?, ?, ?, ?)`, k.day, k.reseller, n[0], n[1], n[2], n[3]); err != nil {
				return 0, err
			}
		}
	}
	res, err := tx.Exec(`DELETE FROM ahrefs_bar_usage_log WHERE created_at < ? AND id <= ?`, cut, last.Int64)
	if err != nil {
		return 0, err
	}
	removed, _ := res.RowsAffected()
	return removed, tx.Commit()
}
