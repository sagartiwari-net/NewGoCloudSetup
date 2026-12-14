package main

import (
	"log"
	"strings"
	"time"
)

const (
	hostReportRefreshEvery = 2 * time.Minute
	hostReportRefreshBatch = 12
	hostReportLookupGap    = 1500 * time.Millisecond // stay under ip-api free ~45/min
	hostReportLoginLookback = 14 * 24 * time.Hour
)

// pollUnknownHostReports slowly backfills Host report rows that were saved as
// unknown / empty, and creates reports for login IPs that never got one
// (Recent IPs shows "unknown" until a host_reports row exists for that user+IP).
func (s *server) pollUnknownHostReports() {
	time.Sleep(20 * time.Second)
	s.refreshUnknownHostReports()
	ticker := time.NewTicker(hostReportRefreshEvery)
	defer ticker.Stop()
	for range ticker.C {
		s.refreshUnknownHostReports()
	}
}

func (s *server) refreshUnknownHostReports() {
	lookupsLeft := hostReportRefreshBatch
	updated := s.refreshBadHostReportRows(&lookupsLeft)
	inserted := s.refreshMissingLoginHostReports(&lookupsLeft)
	if updated > 0 || inserted > 0 {
		log.Printf("[host-report-refresh] updated=%d inserted=%d", updated, inserted)
	}
}

func (s *server) refreshBadHostReportRows(lookupsLeft *int) int {
	if lookupsLeft == nil || *lookupsLeft <= 0 {
		return 0
	}
	rows, err := s.db.Query(`SELECT client_ip FROM host_reports
		WHERE TRIM(COALESCE(client_ip,'')) <> ''
		  AND (
			LOWER(TRIM(COALESCE(ip_type,''))) IN ('', 'unknown')
			OR (TRIM(COALESCE(org,'')) = '' AND TRIM(COALESCE(location,'')) = '')
		  )
		GROUP BY client_ip
		ORDER BY MAX(id) DESC
		LIMIT ?`, *lookupsLeft)
	if err != nil {
		log.Printf("[host-report-refresh] bad-rows query: %v", err)
		return 0
	}
	var ips []string
	for rows.Next() {
		var ip string
		if rows.Scan(&ip) == nil {
			ip = strings.TrimSpace(ip)
			if publicIP(ip) != "" {
				ips = append(ips, ip)
			}
		}
	}
	rows.Close()

	updated := 0
	for i, ip := range ips {
		if *lookupsLeft <= 0 {
			break
		}
		if i > 0 || updated > 0 {
			time.Sleep(hostReportLookupGap)
		}
		*lookupsLeft--
		kind, org, location, ok := classifyIPStrict(ip)
		if !ok {
			continue
		}
		res, err := s.db.Exec(`UPDATE host_reports
			SET ip_type=?, org=?, location=?
			WHERE client_ip=?
			  AND (
				LOWER(TRIM(COALESCE(ip_type,''))) IN ('', 'unknown')
				OR (TRIM(COALESCE(org,'')) = '' AND TRIM(COALESCE(location,'')) = '')
			  )`, kind, org, location, ip)
		if err != nil {
			log.Printf("[host-report-refresh] update %s: %v", ip, err)
			continue
		}
		if n, _ := res.RowsAffected(); n > 0 {
			updated += int(n)
			log.Printf("[host-report-refresh] update %s → %s (%s)", ip, kind, org)
		}
	}
	return updated
}

type loginIPNeed struct {
	websiteID int
	username  string
	ip        string
}

func (s *server) refreshMissingLoginHostReports(lookupsLeft *int) int {
	if lookupsLeft == nil || *lookupsLeft <= 0 {
		return 0
	}
	since := time.Now().UTC().Add(-hostReportLoginLookback).Format(time.RFC3339)
	// Login IPs that have no good host_reports row for this username+IP
	// (Recent IPs joins on username — global classify of another user does not help the UI).
	rows, err := s.db.Query(`SELECT e.website_id, e.username, e.client_ip
		FROM login_events e
		WHERE e.logged_in_at >= ?
		  AND TRIM(COALESCE(e.client_ip,'')) <> ''
		  AND TRIM(COALESCE(e.username,'')) <> ''
		  AND NOT EXISTS (
			SELECT 1 FROM host_reports h
			WHERE h.client_ip = e.client_ip AND h.username = e.username
			  AND LOWER(TRIM(COALESCE(h.ip_type,''))) NOT IN ('', 'unknown')
			  AND (TRIM(COALESCE(h.org,'')) <> '' OR TRIM(COALESCE(h.location,'')) <> '')
		  )
		GROUP BY e.website_id, e.username, e.client_ip
		ORDER BY MAX(e.logged_in_at) DESC
		LIMIT ?`, since, *lookupsLeft)
	if err != nil {
		log.Printf("[host-report-refresh] login-gap query: %v", err)
		return 0
	}
	var needs []loginIPNeed
	seenIP := map[string]bool{} // one ip-api call per distinct IP this tick
	for rows.Next() {
		var n loginIPNeed
		if rows.Scan(&n.websiteID, &n.username, &n.ip) != nil {
			continue
		}
		n.ip = strings.TrimSpace(n.ip)
		n.username = strings.TrimSpace(n.username)
		if n.websiteID <= 0 || n.username == "" || publicIP(n.ip) == "" {
			continue
		}
		needs = append(needs, n)
	}
	rows.Close()

	cache := map[string][3]string{} // ip → kind, org, location
	inserted := 0
	for _, n := range needs {
		kind, org, location := "", "", ""
		if cached, ok := cache[n.ip]; ok {
			kind, org, location = cached[0], cached[1], cached[2]
		} else {
			if *lookupsLeft <= 0 {
				break
			}
			if len(seenIP) > 0 {
				time.Sleep(hostReportLookupGap)
			}
			*lookupsLeft--
			seenIP[n.ip] = true
			var ok bool
			kind, org, location, ok = classifyIPStrict(n.ip)
			if !ok {
				continue
			}
			cache[n.ip] = [3]string{kind, org, location}
		}
		if kind == "" {
			continue
		}
		// Skip if a good row appeared concurrently.
		var good int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM host_reports
			WHERE client_ip=? AND username=?
			  AND LOWER(TRIM(COALESCE(ip_type,''))) NOT IN ('', 'unknown')
			  AND (TRIM(COALESCE(org,'')) <> '' OR TRIM(COALESCE(location,'')) <> '')`,
			n.ip, n.username).Scan(&good)
		if good > 0 {
			continue
		}
		_, err := s.db.Exec(`INSERT INTO host_reports (website_id, username, client_ip, ip_type, org, location, created_at)
			VALUES (?,?,?,?,?,?,?)`,
			n.websiteID, n.username, n.ip, kind, org, location, time.Now().UTC().Format(time.RFC3339))
		if err != nil {
			log.Printf("[host-report-refresh] insert %s user=%s: %v", n.ip, n.username, err)
			continue
		}
		inserted++
		log.Printf("[host-report-refresh] insert %s user=%s → %s (%s)", n.ip, n.username, kind, org)
	}
	return inserted
}

// classifyIPStrict is like classifyIPDetailed but returns ok=false when ip-api fails,
// so we never overwrite "unknown" with a fake residential label.
func classifyIPStrict(ip string) (kind, org, location string, ok bool) {
	kind, org, location, _ = classifyIPDetailed(ip)
	if org == "" && location == "" {
		return "", "", "", false
	}
	if kind == "" {
		kind = "residential"
	}
	return kind, org, location, true
}
