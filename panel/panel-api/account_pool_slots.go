package main

// A website may keep more than one Auto-Pool account logged in at a time: the
// saved "auto login slots" number. These helpers bring it up to that number.

func (s *server) activePoolCount(websiteID int) int {
	var n int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM account_pool WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='active' AND LENGTH(COALESCE(cookie,''))>0`, websiteID).Scan(&n)
	return n
}

// poolActiveTarget is how many accounts stay active. An explicit switch or
// failover still needs one when the saved number is 0.
func (s *server) poolActiveTarget(websiteID int) int {
	return max(1, s.getAutoLoginSlotLimit(websiteID))
}

// fillAutoLoginSlots logs in waiting accounts, one after the other, until the
// saved number is active. It stops at the first error, so a captcha is not
// followed by more logins.
func (s *server) fillAutoLoginSlots(websiteID int, reason string) error {
	limit := s.getAutoLoginSlotLimit(websiteID)
	for i := 0; i < limit && s.activePoolCount(websiteID) < limit; i++ {
		if _, _, err := s.activateSemrushPool(websiteID, 0, "", reason, true); err != nil {
			return err
		}
	}
	return nil
}

// refillAutoLoginSlots runs after an account was lost while others still work.
func (s *server) refillAutoLoginSlots(websiteID int) {
	if s.getAutoLoginSlotLimit(websiteID) > 1 && !s.isAutoPoolMirrorInactive(websiteID) {
		_ = s.fillAutoLoginSlots(websiteID, "auto_fill")
	}
}

// demoteExtraPoolAccounts makes room for keepID: the accounts used longest ago
// go back to standby until no more than the saved number is active.
func (s *server) demoteExtraPoolAccounts(websiteID, keepID int) {
	rows, err := s.db.Query(`SELECT id FROM account_pool WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='active' AND id<>?
		ORDER BY last_used_at DESC, id DESC`, websiteID, keepID)
	if err != nil {
		return
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	room := s.poolActiveTarget(websiteID) - 1
	for i := room; i < len(ids); i++ {
		_, _ = s.db.Exec(`UPDATE account_pool SET status='standby' WHERE id=?`, ids[i])
	}
}
