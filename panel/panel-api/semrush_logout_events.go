package main

import (
	"strings"
	"time"
)

// logoutSessionContext finds the panel end-user tied to a Semrush session (for Analytics → Logouts + Telegram).
func (s *server) logoutSessionContext(websiteID, mappedAccountID int) (username, clientIP string) {
	if websiteID <= 0 {
		return "", ""
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if mappedAccountID > 0 {
		_ = s.db.QueryRow(`SELECT username, COALESCE(client_ip,'') FROM live_sessions
			WHERE website_id=? AND assigned_account_id=? AND expires_at>?
			ORDER BY created_at DESC LIMIT 1`, websiteID, mappedAccountID, now).Scan(&username, &clientIP)
	}
	if strings.TrimSpace(username) == "" {
		_ = s.db.QueryRow(`SELECT username, COALESCE(client_ip,'') FROM live_sessions
			WHERE website_id=? AND expires_at>?
			ORDER BY created_at DESC LIMIT 1`, websiteID, now).Scan(&username, &clientIP)
	}
	return strings.TrimSpace(username), strings.TrimSpace(clientIP)
}

func (s *server) nextMappedAccountName(websiteID, excludeID int) string {
	var name string
	err := s.db.QueryRow(`SELECT name FROM accounts
		WHERE website_id=? AND LOWER(status)='active' AND LENGTH(TRIM(COALESCE(cookie,'')))>10 AND id<>?
		ORDER BY CASE WHEN last_used_at='' THEN 0 ELSE 1 END, last_used_at ASC, id ASC LIMIT 1`,
		websiteID, excludeID).Scan(&name)
	if err != nil || strings.TrimSpace(name) == "" {
		return "(none)"
	}
	return name
}

func (s *server) recordMappedSemrushLogout(websiteID, accountID int, nextAccount, reason, username, clientIP string) {
	if websiteID <= 0 || accountID <= 0 {
		return
	}
	fromName := ""
	_ = s.db.QueryRow(`SELECT name FROM accounts WHERE id=? AND website_id=?`, accountID, websiteID).Scan(&fromName)
	fromName = strings.TrimSpace(fromName)
	if fromName == "" {
		return
	}
	if strings.TrimSpace(username) == "" {
		username, clientIP = s.logoutSessionContext(websiteID, accountID)
	}
	toName := strings.TrimSpace(nextAccount)
	if toName == "" {
		toName = s.nextMappedAccountName(websiteID, accountID)
	}
	if strings.TrimSpace(reason) == "" {
		reason = "logged_out"
	}
	s.insertLogoutEvent(websiteID, username, fromName, toName, reason, clientIP)
	if toName != "" && toName != "(none)" {
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = s.db.Exec(`INSERT INTO switch_events (website_id, username, from_account_name, to_account_name, reason, switched_at) VALUES (?,?,?,?,?,?)`,
			websiteID, username, fromName, toName, reason, now)
	}
}

func (s *server) recordPoolSemrushLogout(websiteID, failedPoolID int, nextLabel, reason, username, clientIP string) {
	if websiteID <= 0 || failedPoolID <= 0 {
		return
	}
	fromName := ""
	_ = s.db.QueryRow(`SELECT email FROM account_pool WHERE id=? AND website_id=?`, failedPoolID, websiteID).Scan(&fromName)
	fromName = strings.TrimSpace(fromName)
	if fromName == "" {
		return
	}
	if strings.TrimSpace(username) == "" {
		username, clientIP = s.logoutSessionContext(websiteID, 0)
	}
	toName := strings.TrimSpace(nextLabel)
	if toName == "" {
		toName = "(none)"
	}
	if strings.TrimSpace(reason) == "" {
		reason = "disabled"
	}
	s.insertLogoutEvent(websiteID, username, fromName, toName, reason, clientIP)
}