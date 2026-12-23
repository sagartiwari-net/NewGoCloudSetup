package main

import (
	"log"
	"time"
)

// maintenanceLoop: idle sessions, 1-day usage retention, expired custom limits.
func (s *server) maintenanceLoop() {
	t := time.NewTicker(2 * time.Minute)
	defer t.Stop()
	s.runMaintenance("startup")
	for range t.C {
		s.runMaintenance("tick")
	}
}

func (s *server) runMaintenance(reason string) {
	now := time.Now().UTC()
	idleCut := s.dbTime(now.Add(-s.sessionTTL()))
	logCut := s.dbTime(now.Add(-24 * time.Hour))
	hourlyCut := s.dbTime(now.Add(-36 * time.Hour))
	loc := mustLoc(s.cfg.Timezone)
	local := now.In(loc)
	// Keep today + yesterday IST daily rows; drop older.
	dayKeep := local.AddDate(0, 0, -1).Format("2006-01-02")
	todayIST := local.Format("2006-01-02")

	if res, err := s.db.Exec(`DELETE FROM ahrefs_bar_sessions WHERE expires_at < ? OR last_seen < ?`, idleCut, idleCut); err != nil {
		log.Printf("[maint] sessions: %v", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[maint] sessions removed=%d (%s)", n, reason)
	}

	if n, err := s.foldUsageLog(logCut); err != nil {
		log.Printf("[maint] usage_log: %v", err)
	} else if n > 0 {
		log.Printf("[maint] usage_log moved to daily totals=%d", n)
	}
	totalsKeep := now.Add(330*time.Minute).AddDate(0, 0, 1-usageTotalsDays).Format("2006-01-02")
	if _, err := s.db.Exec(`DELETE FROM ahrefs_bar_usage_totals WHERE day_ist < ?`, totalsKeep); err != nil {
		log.Printf("[maint] usage_totals: %v", err)
	}

	if res, err := s.db.Exec(`DELETE FROM ahrefs_bar_usage_hourly WHERE bucket_start < ?`, hourlyCut); err != nil {
		log.Printf("[maint] usage_hourly: %v", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[maint] usage_hourly removed=%d", n)
	}

	if res, err := s.db.Exec(`DELETE FROM ahrefs_bar_usage_daily WHERE day_ist < ?`, dayKeep); err != nil {
		log.Printf("[maint] usage_daily: %v", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[maint] usage_daily removed=%d (keep >= %s, today=%s)", n, dayKeep, todayIST)
	}

	// Custom overrides past expires_at (DATE = last valid IST day) → delete → reseller defaults.
	if res, err := s.db.Exec(`
DELETE FROM ahrefs_bar_user_limits
WHERE expires_at IS NOT NULL AND TRIM(expires_at) <> '' AND expires_at < ?`, todayIST); err != nil {
		log.Printf("[maint] user_limits expire: %v", err)
	} else if n, _ := res.RowsAffected(); n > 0 {
		log.Printf("[maint] expired custom limits removed=%d", n)
	}
}

func (s *server) sessionTTL() time.Duration {
	if s.cfg.SessionTTL > 0 {
		return s.cfg.SessionTTL
	}
	return 30 * time.Minute
}
