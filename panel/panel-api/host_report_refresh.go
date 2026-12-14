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
)

// pollUnknownHostReports slowly backfills Host report rows that were saved as
// unknown / empty (lookup timeout or tool-side stub) so VPN/proxy/hosting show correctly.
func (s *server) pollUnknownHostReports() {
	// First pass shortly after boot, then on a steady ticker.
	time.Sleep(20 * time.Second)
	s.refreshUnknownHostReports()
	ticker := time.NewTicker(hostReportRefreshEvery)
	defer ticker.Stop()
	for range ticker.C {
		s.refreshUnknownHostReports()
	}
}

func (s *server) refreshUnknownHostReports() {
	rows, err := s.db.Query(`SELECT client_ip FROM host_reports
		WHERE TRIM(COALESCE(client_ip,'')) <> ''
		  AND (
			LOWER(TRIM(COALESCE(ip_type,''))) IN ('', 'unknown')
			OR (TRIM(COALESCE(org,'')) = '' AND TRIM(COALESCE(location,'')) = '')
		  )
		GROUP BY client_ip
		ORDER BY MAX(id) DESC
		LIMIT ?`, hostReportRefreshBatch)
	if err != nil {
		log.Printf("[host-report-refresh] query: %v", err)
		return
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
	if len(ips) == 0 {
		return
	}

	updated := 0
	for i, ip := range ips {
		if i > 0 {
			time.Sleep(hostReportLookupGap)
		}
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
			log.Printf("[host-report-refresh] %s → %s (%s)", ip, kind, org)
		}
	}
	if updated > 0 {
		log.Printf("[host-report-refresh] updated %d row(s) across %d IP(s)", updated, len(ips))
	}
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
