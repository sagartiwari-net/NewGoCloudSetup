package main

import (
	"database/sql"
	"net/http"
	"strconv"
	"strings"
	"time"
)

func maskAhrefsBarToken(tok string) string {
	tok = strings.TrimSpace(tok)
	if tok == "" {
		return ""
	}
	if len(tok) <= 14 {
		n := 4
		if len(tok) < n {
			n = len(tok)
		}
		return tok[:n] + "…"
	}
	return tok[:8] + "…" + tok[len(tok)-4:]
}

func (s *server) ahrefsBarStickyMinutes(resellerID int) int {
	var sticky int
	err := s.db.QueryRow(`SELECT sticky_minutes FROM ahrefs_bar_reseller_settings WHERE reseller_id=?`, resellerID).Scan(&sticky)
	if err != nil || sticky <= 0 {
		return 20
	}
	return sticky
}

// listAhrefsBarSessions — live toolbar sessions + sticky Ahrefs account assignment.
func (s *server) listAhrefsBarSessions(w http.ResponseWriter, r *http.Request) {
	op, ok := s.authAhrefsBar(w, r)
	if !ok {
		return
	}
	page, size, q := pageQuery(r)
	where, args, _ := s.ahrefsBarScope(op, r)
	// Qualify for join.
	where = strings.ReplaceAll(where, "reseller_id", "s.reseller_id")
	if q != "" {
		where += " AND (s.amember_login LIKE ? OR s.email LIKE ? OR s.name LIKE ? OR s.portal_url LIKE ?)"
		like := "%" + q + "%"
		args = append(args, like, like, like, like)
	}
	if acc := strings.TrimSpace(r.URL.Query().Get("accountId")); acc != "" && acc != "0" {
		if n, err := strconv.ParseInt(acc, 10, 64); err == nil && n > 0 {
			where += " AND s.sticky_account_id = ?"
			args = append(args, n)
		}
	}
	nowT := time.Now().UTC()
	now := nowT.Format("2006-01-02 15:04:05")
	// Only recently active sessions count as "live" (not every unexpired mint).
	seenSince := nowT.Add(-45 * time.Minute).Format("2006-01-02 15:04:05")
	where += " AND s.expires_at > ? AND s.last_seen > ?"
	args = append(args, now, seenSince)
	// One current token per reseller+login (freshest last_seen).
	where += ` AND s.token = (
  SELECT s2.token FROM ahrefs_bar_sessions s2
  WHERE s2.reseller_id = s.reseller_id AND s2.amember_login = s.amember_login
    AND s2.expires_at > ? AND s2.last_seen > ?
  ORDER BY s2.last_seen DESC, s2.created_at DESC, s2.token DESC
  LIMIT 1
)`
	args = append(args, now, seenSince)

	baseFrom := `
FROM ahrefs_bar_sessions s
LEFT JOIN ahrefs_bar_accounts a ON a.id = s.sticky_account_id
WHERE ` + where
	var total int
	_ = s.db.QueryRow(`SELECT COUNT(*) `+baseFrom, args...).Scan(&total)
	qArgs := append(append([]any{}, args...), size, (page-1)*size)
	rows, err := s.db.Query(`
SELECT s.token, s.reseller_id, COALESCE(s.amember_login,''), COALESCE(s.email,''), COALESCE(s.name,''),
       COALESCE(s.portal_url,''), COALESCE(s.expires_at,''), COALESCE(s.last_seen,''), COALESCE(s.created_at,''),
       COALESCE(s.sticky_account_id,0), COALESCE(s.sticky_until,''),
       COALESCE(a.name,''), COALESCE(a.status,''), COALESCE(a.last_error,'')
`+baseFrom+`
ORDER BY s.last_seen DESC
LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		// Table may be missing if bar-api never migrated — soft empty.
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "doesn't exist") || strings.Contains(msg, "no such table") {
			writeJSON(w, 200, map[string]any{"items": []any{}, "total": 0, "page": page, "pageSize": size})
			return
		}
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	items := []any{}
	for rows.Next() {
		var tok, login, email, name, portal, expires, lastSeen, created, stickyUntil, accName, accStatus, lastErr string
		var rid, stickyID int64
		_ = rows.Scan(&tok, &rid, &login, &email, &name, &portal, &expires, &lastSeen, &created,
			&stickyID, &stickyUntil, &accName, &accStatus, &lastErr)
		stickyLive := stickyID > 0 && stickyUntil != "" && stickyUntil > now
		items = append(items, map[string]any{
			"token":               tok,
			"token_mask":          maskAhrefsBarToken(tok),
			"reseller_id":         rid,
			"reseller_username":   s.ahrefsBarResellerLabel(rid),
			"amember_login":       login,
			"email":               email,
			"name":                name,
			"portal_url":          portal,
			"expires_at":          expires,
			"last_seen":           lastSeen,
			"created_at":          created,
			"sticky_account_id":   stickyID,
			"sticky_until":        stickyUntil,
			"sticky_live":         stickyLive,
			"sticky_account_name": accName,
			"sticky_account_status": accStatus,
			"sticky_account_error":  lastErr,
		})
	}
	writeJSON(w, 200, map[string]any{"items": items, "total": total, "page": page, "pageSize": size})
}

// assignAhrefsBarSessionSticky pins a live session to one pool account (or clears sticky).
// force=true reactivates a bad/cooldown account so you can test it manually.
func (s *server) assignAhrefsBarSessionSticky(w http.ResponseWriter, r *http.Request) {
	op, ok := s.authAhrefsBar(w, r)
	if !ok {
		return
	}
	var body struct {
		Token     string `json:"token"`
		AccountID int64  `json:"account_id"`
		Minutes   int    `json:"minutes"`
		Force     bool   `json:"force"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	tok := strings.TrimSpace(body.Token)
	if tok == "" {
		writeErr(w, 400, "token required")
		return
	}
	var resellerID int
	var expires string
	err := s.db.QueryRow(`SELECT reseller_id, COALESCE(expires_at,'') FROM ahrefs_bar_sessions WHERE token=?`, tok).
		Scan(&resellerID, &expires)
	if err == sql.ErrNoRows {
		writeErr(w, 404, "Session not found")
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if op.Role != "master" && resellerID != op.ID {
		writeErr(w, 403, "Not your session")
		return
	}
	now := time.Now().UTC()
	if expires != "" {
		if t, e := time.Parse("2006-01-02 15:04:05", expires); e == nil && t.Before(now) {
			writeErr(w, 400, "Session already expired")
			return
		}
	}

	if body.AccountID <= 0 {
		_, err = s.db.Exec(`UPDATE ahrefs_bar_sessions SET sticky_account_id=NULL, sticky_until=NULL WHERE token=?`, tok)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"status": "ok", "sticky_account_id": 0, "cleared": true})
		return
	}

	var accReseller int
	var accStatus, accName string
	err = s.db.QueryRow(`SELECT reseller_id, COALESCE(status,''), COALESCE(name,'') FROM ahrefs_bar_accounts WHERE id=?`, body.AccountID).
		Scan(&accReseller, &accStatus, &accName)
	if err == sql.ErrNoRows {
		writeErr(w, 404, "Account not found")
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if accReseller != resellerID {
		writeErr(w, 400, "Account belongs to a different reseller than this session")
		return
	}
	if op.Role != "master" && accReseller != op.ID {
		writeErr(w, 403, "Not your account")
		return
	}

	reactivated := false
	if body.Force || accStatus == "bad" || accStatus == "cooldown" || accStatus == "disabled" {
		if !body.Force && accStatus != "active" {
			writeErr(w, 400, "Account is "+accStatus+" — enable Force to reactivate and assign for testing")
			return
		}
		_, err = s.db.Exec(`
UPDATE ahrefs_bar_accounts
SET status='active', last_error='', cooldown_until=NULL, updated_at=?
WHERE id=?`, now.Format("2006-01-02 15:04:05"), body.AccountID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		reactivated = true
		accStatus = "active"
	}

	mins := body.Minutes
	if mins <= 0 {
		mins = s.ahrefsBarStickyMinutes(resellerID)
	}
	if mins < 1 {
		mins = 20
	}
	until := now.Add(time.Duration(mins) * time.Minute).Format("2006-01-02 15:04:05")
	_, err = s.db.Exec(`
UPDATE ahrefs_bar_sessions
SET sticky_account_id=?, sticky_until=?
WHERE token=?`, body.AccountID, until, tok)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"status":              "ok",
		"sticky_account_id":   body.AccountID,
		"sticky_account_name": accName,
		"sticky_account_status": accStatus,
		"sticky_until":        until,
		"sticky_minutes":      mins,
		"reactivated":         reactivated,
	})
}
