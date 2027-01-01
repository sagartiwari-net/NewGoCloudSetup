package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	poolFailoverMu    sync.Mutex
	poolFailoverLocks = map[string]*sync.Mutex{}
	poolAlertMu       sync.Mutex
	poolAlertLast     = map[string]time.Time{}
	poolProxyMu       sync.Mutex
	poolProxyCooldown = map[string]time.Time{}
)

func isProxyInCooldown(p string) bool {
	poolProxyMu.Lock()
	defer poolProxyMu.Unlock()
	if until, ok := poolProxyCooldown[p]; ok {
		if time.Now().Before(until) {
			return true
		}
		delete(poolProxyCooldown, p)
	}
	return false
}

func markProxyCooldown(p string, d time.Duration) {
	poolProxyMu.Lock()
	poolProxyCooldown[p] = time.Now().Add(d)
	poolProxyMu.Unlock()
}

func (s *server) listRotationProxies(websiteID int, accountProxy string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(p string) {
		if seen[p] {
			return
		}
		seen[p] = true
		out = append(out, p)
	}
	if ap := normalizeProxyURL("", accountProxy); ap != "" {
		add(ap)
	}
	// Strictly isolate proxies to the reseller who owns this website!
	var ownerOpID int
	_ = s.db.QueryRow(`SELECT operator_id FROM operator_websites WHERE website_id=? LIMIT 1`, websiteID).Scan(&ownerOpID)
	isResellerOwned := false
	if ownerOpID > 0 {
		var role string
		_ = s.db.QueryRow(`SELECT LOWER(COALESCE(role,'')) FROM operators WHERE id=?`, ownerOpID).Scan(&role)
		isResellerOwned = (role != "master")
	}
	var rows *sql.Rows
	var err error
	if ownerOpID > 0 {
		rows, err = s.db.Query(`SELECT proxy_type, endpoint FROM proxies WHERE LOWER(status)='active' AND operator_id=? ORDER BY id ASC`, ownerOpID)
	} else {
		rows, err = s.db.Query(`SELECT proxy_type, endpoint FROM proxies WHERE LOWER(status)='active' AND operator_id IN (0, 1) ORDER BY id ASC`)
	}
	if err == nil {
		for rows.Next() {
			var pt, ep string
			if rows.Scan(&pt, &ep) == nil {
				if norm := normalizeProxyURL(pt, ep); norm != "" {
					add(norm)
				}
			}
		}
		rows.Close()
	}
	// Strict reseller proxy enforcement: resellers NEVER fall back to direct VPS IP!
	if !isResellerOwned {
		add("")
	}
	return out
}

// semrushLogin is replaced in tests.
var semrushLogin = semrushHTTPLogin

var semrushLoginSem = make(chan struct{}, 3)

// semrushLoginWithRotation tries each non-cooled-down proxy (HTTP/HTTPS/SOCKS5) in order.
// If a proxy hits recaptcha or network/proxy error, that IP is cooled down for 10 min
// and the next proxy is tried immediately for the SAME account.
func (s *server) semrushLoginWithRotation(websiteID int, email, password, accountProxy string) (semrushLoginResult, string, error) {
	semrushLoginSem <- struct{}{}
	defer func() { <-semrushLoginSem }()

	candidates := s.listRotationProxies(websiteID, accountProxy)
	if len(candidates) == 0 {
		msg := "No active proxy configured — add an active proxy first (direct server IP login disabled)"
		go s.notifyPoolStatus(websiteID, "no_proxy", email, "", msg)
		return semrushLoginResult{NextStatus: "standby", Message: msg}, "", fmt.Errorf("%s", msg)
	}
	var lastRes semrushLoginResult
	var lastErr error
	triedAny := false
	allProxyFailures := true
	for _, p := range candidates {
		if isProxyInCooldown(p) {
			continue
		}
		triedAny = true
		res, err := semrushLogin(email, password, p)
		if err == nil {
			return res, p, nil
		}
		lastRes, lastErr = res, err
		if isIPOrProxyError(res, err) {
			markProxyCooldown(p, 10*time.Minute)
			continue
		}
		// Account-level error (disabled, bad_creds) — no need to try other proxies.
		allProxyFailures = false
		return res, p, err
	}
	if !triedAny {
		msg := "All saved proxies are in 10m cooldown (failed/captcha) — please update your proxy"
		go s.notifyPoolStatus(websiteID, "proxy_failed", email, "", msg)
		return semrushLoginResult{NextStatus: "standby", Message: msg}, "", fmt.Errorf("%s", msg)
	}
	if allProxyFailures {
		msg := "All saved proxies failed/not working (" + strings.TrimSpace(lastRes.Message) + ") — please update your proxy"
		go s.notifyPoolStatus(websiteID, "proxy_failed", email, "", msg)
		return semrushLoginResult{NextStatus: "standby", Message: msg}, "", fmt.Errorf("%s", msg)
	}
	return lastRes, "", lastErr
}

func shouldSendPoolAlert(key string, window time.Duration) bool {
	poolAlertMu.Lock()
	defer poolAlertMu.Unlock()
	if t, ok := poolAlertLast[key]; ok && time.Since(t) < window {
		return false
	}
	poolAlertLast[key] = time.Now()
	return true
}

func clearPoolExhaustedAlert(websiteID int) {
	poolAlertMu.Lock()
	delete(poolAlertLast, fmt.Sprintf("exhausted:%d", websiteID))
	poolAlertMu.Unlock()
}

func getPoolLock(websiteID int, toolName string) *sync.Mutex {
	key := fmt.Sprintf("%d:%s", websiteID, strings.ToLower(strings.TrimSpace(toolName)))
	poolFailoverMu.Lock()
	defer poolFailoverMu.Unlock()
	if m, ok := poolFailoverLocks[key]; ok {
		return m
	}
	m := &sync.Mutex{}
	poolFailoverLocks[key] = m
	return m
}

func ensureAccountPoolTable(db *sql.DB, isMySQL bool) {
	if isMySQL {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS account_pool (
			id INT PRIMARY KEY AUTO_INCREMENT,
			website_id INT NOT NULL DEFAULT 0,
			operator_id INT NOT NULL DEFAULT 0,
			tool_name VARCHAR(64) NOT NULL,
			email VARCHAR(255) NOT NULL,
			password VARCHAR(255) NOT NULL,
			proxy VARCHAR(255) NOT NULL DEFAULT '',
			status VARCHAR(32) NOT NULL DEFAULT 'standby',
			cookie MEDIUMTEXT NOT NULL,
			cookie_updated_at VARCHAR(64) NOT NULL DEFAULT '',
			last_error TEXT NOT NULL,
			last_used_at VARCHAR(64) NOT NULL DEFAULT '',
			cooldown_until VARCHAR(64) NOT NULL DEFAULT '',
			notes TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL DEFAULT '',
			failed_at VARCHAR(64) NOT NULL DEFAULT '',
			INDEX idx_account_pool_site_tool (website_id, tool_name, status),
			INDEX idx_account_pool_op (operator_id, tool_name)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS account_pool_events (
			id INT PRIMARY KEY AUTO_INCREMENT,
			website_id INT NOT NULL,
			tool_name VARCHAR(64) NOT NULL,
			event_type VARCHAR(32) NOT NULL,
			from_email VARCHAR(255) NOT NULL DEFAULT '',
			to_email VARCHAR(255) NOT NULL DEFAULT '',
			reason TEXT NOT NULL,
			created_at VARCHAR(64) NOT NULL DEFAULT '',
			INDEX idx_pool_events_site (website_id, created_at)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
		return
	}
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS account_pool (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		website_id INTEGER NOT NULL DEFAULT 0,
		operator_id INTEGER NOT NULL DEFAULT 0,
		tool_name TEXT NOT NULL,
		email TEXT NOT NULL,
		password TEXT NOT NULL,
		proxy TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL DEFAULT 'standby',
		cookie TEXT NOT NULL DEFAULT '',
		cookie_updated_at TEXT NOT NULL DEFAULT '',
		last_error TEXT NOT NULL DEFAULT '',
		last_used_at TEXT NOT NULL DEFAULT '',
		cooldown_until TEXT NOT NULL DEFAULT '',
		notes TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT '',
		failed_at TEXT NOT NULL DEFAULT ''
	)`)
	_, _ = db.Exec(`ALTER TABLE account_pool ADD COLUMN failed_at TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_account_pool_site_tool ON account_pool(website_id, tool_name, status)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_account_pool_op ON account_pool(operator_id, tool_name)`)
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS account_pool_events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		website_id INTEGER NOT NULL,
		tool_name TEXT NOT NULL,
		event_type TEXT NOT NULL,
		from_email TEXT NOT NULL DEFAULT '',
		to_email TEXT NOT NULL DEFAULT '',
		reason TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT ''
	)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_pool_events_site ON account_pool_events(website_id, created_at)`)
}

func (s *server) canAccessPoolWebsite(op operator, websiteID int) bool {
	if websiteID <= 0 {
		return true
	}
	if op.Role == "master" {
		return true
	}
	var c int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM operator_websites WHERE operator_id=? AND website_id=?`, op.ID, websiteID).Scan(&c)
	return c > 0
}

func (s *server) poolScopeWhere(op operator, alias string) (string, []any) {
	p := ""
	if alias != "" {
		p = alias + "."
	}
	if op.Role == "master" {
		return "1=1", nil
	}
	return fmt.Sprintf(`((%swebsite_id = 0 AND %soperator_id = ?) OR (%swebsite_id > 0 AND %swebsite_id IN (SELECT website_id FROM operator_websites WHERE operator_id = ?)))`,
		p, p, p, p), []any{op.ID, op.ID}
}

func (s *server) cleanupOldFailedPool() {
	cutoff := time.Now().UTC().Add(-48 * time.Hour).Format(time.RFC3339)
	_, _ = s.db.Exec(`DELETE FROM account_pool WHERE status IN ('disabled','bad_creds') AND failed_at <> '' AND failed_at <= ?`, cutoff)
}

func (s *server) resolveWebsiteToolName(websiteID int, fallback string) string {
	if f := strings.ToLower(strings.TrimSpace(fallback)); f != "" {
		return f
	}
	var tName string
	_ = s.db.QueryRow(`SELECT LOWER(COALESCE(t.name,'')) FROM websites w LEFT JOIN tools t ON t.id = w.tool_id WHERE w.id=?`, websiteID).Scan(&tName)
	tName = strings.TrimSpace(tName)
	if strings.Contains(tName, "semrush") || tName == "" {
		return "semrush"
	}
	return tName
}

func (s *server) accountPoolOptions(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	where, args := s.scope(op, "w.id")
	where += ` AND (LOWER(COALESCE(w.kind,'')) = 'auto_pool' OR EXISTS (SELECT 1 FROM account_pool ap WHERE ap.website_id = w.id))`
	rows, err := s.db.Query(`SELECT w.id, w.name, w.domain, LOWER(COALESCE(t.name,'semrush'))
		FROM websites w LEFT JOIN tools t ON t.id = w.tool_id
		WHERE `+where+` ORDER BY w.name ASC`, args...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	websites := []map[string]any{}
	for rows.Next() {
		var id int
		var name, domain, tName string
		if rows.Scan(&id, &name, &domain, &tName) == nil {
			if strings.Contains(tName, "semrush") || tName == "" {
				tName = "semrush"
			}
			websites = append(websites, map[string]any{"id": id, "name": name, "domain": domain, "tool_name": tName})
		}
	}
	rows.Close()
	proxies, err := s.poolProxiesFor(op)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	resellers := []map[string]any{}
	if op.Role == "master" {
		if rrows, rerr := s.db.Query(`SELECT id, username FROM operators WHERE role <> 'master' ORDER BY username ASC`); rerr == nil {
			for rrows.Next() {
				var id int
				var u string
				if rrows.Scan(&id, &u) == nil {
					resellers = append(resellers, map[string]any{"id": id, "username": u})
				}
			}
			rrows.Close()
		}
	}
	writeJSON(w, 200, map[string]any{"websites": websites, "proxies": poolProxyChoices(proxies), "resellers": resellers, "is_master": op.Role == "master"})
}

func (s *server) listAccountPool(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.cleanupOldFailedPool()
	baseWhere, baseArgs := s.poolScopeWhere(op, "ap")
	baseWhere += " AND ap.website_id > 0"
	if v := strings.TrimSpace(r.URL.Query().Get("website_id")); v != "" && v != "all" {
		if wid, err := strconv.Atoi(v); err == nil {
			baseWhere += " AND ap.website_id = ?"
			baseArgs = append(baseArgs, wid)
		}
	}
	if op.Role == "master" {
		if v := strings.TrimSpace(r.URL.Query().Get("reseller_id")); v != "" && v != "all" {
			if rid, err := strconv.Atoi(v); err == nil && rid > 0 {
				baseWhere += " AND ap.website_id IN (SELECT website_id FROM operator_websites WHERE operator_id = ?)"
				baseArgs = append(baseArgs, rid)
			}
		}
	}
	if q := strings.TrimSpace(r.URL.Query().Get("q")); q != "" {
		like := "%" + q + "%"
		baseWhere += " AND (ap.email LIKE ? OR ap.tool_name LIKE ? OR ap.notes LIKE ?)"
		baseArgs = append(baseArgs, like, like, like)
	}

	// Counts across both tabs (before tab filter)
	counts := map[string]int{"active": 0, "standby": 0, "disabled": 0, "bad_creds": 0, "cooldown": 0, "total": 0, "live_tab": 0, "failed_tab": 0}
	if crows, cerr := s.db.Query(`SELECT ap.status, COUNT(*) FROM account_pool ap WHERE `+baseWhere+` GROUP BY ap.status`, baseArgs...); cerr == nil {
		for crows.Next() {
			var st string
			var cnt int
			if crows.Scan(&st, &cnt) == nil {
				counts[st] = cnt
				counts["total"] += cnt
				if st == "active" || st == "standby" {
					counts["live_tab"] += cnt
				} else {
					counts["failed_tab"] += cnt
				}
			}
		}
		crows.Close()
	}

	where := baseWhere
	args := append([]any{}, baseArgs...)
	tab := strings.TrimSpace(r.URL.Query().Get("tab"))
	if tab == "failed" {
		where += " AND ap.status NOT IN ('active','standby')"
	} else if tab == "live" {
		where += " AND ap.status IN ('active','standby')"
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if pageSize < 1 || pageSize > 100 {
		pageSize = 25
	}

	var totalFiltered int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM account_pool ap WHERE `+where, args...).Scan(&totalFiltered)

	qArgs := append(append([]any{}, args...), pageSize, (page-1)*pageSize)
	rows, err := s.db.Query(`SELECT ap.id, ap.website_id, COALESCE(w.name, ''), COALESCE(w.domain, ''),
		ap.operator_id, ap.tool_name, ap.email, ap.password, ap.proxy, ap.status,
		CASE WHEN LENGTH(ap.cookie) > 0 THEN 1 ELSE 0 END,
		ap.cookie_updated_at, ap.last_error, ap.last_used_at, ap.cooldown_until, ap.notes, ap.created_at, COALESCE(ap.failed_at, '')
		FROM account_pool ap
		LEFT JOIN websites w ON w.id = ap.website_id
		WHERE `+where+`
		ORDER BY ap.id ASC LIMIT ? OFFSET ?`, qArgs...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()

	items := []map[string]any{}
	for rows.Next() {
		var id, wid, opID, hasCookie int
		var wName, wDomain, toolName, email, password, proxy, status, cookieAt, lastErr, lastUsed, coolUntil, notes, createdAt, failedAt string
		if rows.Scan(&id, &wid, &wName, &wDomain, &opID, &toolName, &email, &password, &proxy, &status,
			&hasCookie, &cookieAt, &lastErr, &lastUsed, &coolUntil, &notes, &createdAt, &failedAt) != nil {
			continue
		}
		items = append(items, map[string]any{
			"id": id, "website_id": wid, "website_name": wName, "website_domain": wDomain,
			"operator_id": opID, "tool_name": toolName, "email": email, "password": password,
			"proxy": proxy, "status": status, "has_cookie": hasCookie == 1,
			"cookie_updated_at": cookieAt, "last_error": lastErr, "last_used_at": lastUsed,
			"cooldown_until": coolUntil, "notes": notes, "created_at": createdAt, "failed_at": failedAt,
		})
	}
	rows.Close()
	// Name the proxy of each row; its address and login stay on the server.
	list, err := s.poolProxiesFor(op)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	for _, item := range items {
		item["proxy_id"], item["proxy_label"] = describePoolProxy(list, item["proxy"].(string))
		delete(item, "proxy")
	}
	writeJSON(w, 200, map[string]any{
		"items":     items,
		"counts":    counts,
		"page":      page,
		"page_size": pageSize,
		"total":     totalFiltered,
	})
}

func (s *server) saveAccountPool(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	var body struct {
		ID        int    `json:"id"`
		WebsiteID int    `json:"website_id"`
		ToolName  string `json:"tool_name"`
		Email     string `json:"email"`
		Password  string `json:"password"`
		Proxy     string `json:"proxy"`
		ProxyID   *int   `json:"proxy_id"`
		Status    string `json:"status"`
		Notes     string `json:"notes"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	body.ToolName = s.resolveWebsiteToolName(body.WebsiteID, body.ToolName)
	body.Email = strings.TrimSpace(body.Email)
	if body.Email == "" || body.Password == "" {
		writeErr(w, 400, "email and password are required")
		return
	}
	if body.WebsiteID <= 0 {
		writeErr(w, 400, "website_id is required")
		return
	}
	if !s.canAccessPoolWebsite(op, body.WebsiteID) {
		writeErr(w, 403, "Website not allowed")
		return
	}
	if strings.TrimSpace(body.Proxy) != "" {
		writeErr(w, 400, "Choose a proxy from the list. Refresh the page if you do not see it")
		return
	}
	proxyEndpoint := ""
	if body.ProxyID != nil {
		if proxyEndpoint, ok = s.poolProxyEndpoint(w, op, *body.ProxyID); !ok {
			return
		}
	}
	if body.Status == "" {
		body.Status = "standby"
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if body.ID == 0 {
		res, err := s.db.Exec(`INSERT INTO account_pool
			(website_id, operator_id, tool_name, email, password, proxy, status, cookie, last_error, notes, created_at)
			VALUES (?,?,?,?,?,?,?,'','',?,?)`,
			body.WebsiteID, op.ID, body.ToolName, body.Email, body.Password, proxyEndpoint,
			body.Status, strings.TrimSpace(body.Notes), now)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		id, _ := res.LastInsertId()
		if strings.EqualFold(body.ToolName, "semrush") {
			go s.autoWakeAccountPool(body.WebsiteID)
		}
		writeJSON(w, 200, map[string]any{"id": id, "ok": true})
		return
	}
	where, args := s.poolScopeWhere(op, "")
	qArgs := append([]any{body.WebsiteID, body.ToolName, body.Email, body.Password, body.ProxyID != nil, proxyEndpoint, body.Status, strings.TrimSpace(body.Notes), body.ID}, args...)
	res, err := s.db.Exec(`UPDATE account_pool SET website_id=?, tool_name=?, email=?, password=?, proxy=CASE WHEN ? THEN ? ELSE proxy END, status=?, notes=? WHERE id=? AND `+where, qArgs...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		writeErr(w, 404, "Account not found")
		return
	}
	writeJSON(w, 200, map[string]any{"id": body.ID, "ok": true})
}

func (s *server) bulkAddAccountPool(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	var body struct {
		WebsiteID int    `json:"website_id"`
		ToolName  string `json:"tool_name"`
		Proxy     string `json:"proxy"`
		ProxyID   int    `json:"proxy_id"`
		Lines     string `json:"lines"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	body.ToolName = s.resolveWebsiteToolName(body.WebsiteID, body.ToolName)
	if strings.TrimSpace(body.Lines) == "" {
		writeErr(w, 400, "lines are required")
		return
	}
	if body.WebsiteID <= 0 {
		writeErr(w, 400, "website_id is required")
		return
	}
	if !s.canAccessPoolWebsite(op, body.WebsiteID) {
		writeErr(w, 403, "Website not allowed")
		return
	}
	if strings.TrimSpace(body.Proxy) != "" {
		writeErr(w, 400, "Choose a proxy from the list. Refresh the page if you do not see it")
		return
	}
	proxyEndpoint, ok := s.poolProxyEndpoint(w, op, body.ProxyID)
	if !ok {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	added := 0
	skipped := 0
	for _, rawLine := range strings.Split(body.Lines, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		var email, password string
		for _, sep := range []string{"|", "\t", ":"} {
			if idx := strings.Index(line, sep); idx > 0 {
				email = strings.TrimSpace(line[:idx])
				password = strings.TrimSpace(line[idx+1:])
				break
			}
		}
		if email == "" || password == "" {
			skipped++
			continue
		}
		_, err := s.db.Exec(`INSERT INTO account_pool
			(website_id, operator_id, tool_name, email, password, proxy, status, cookie, last_error, notes, created_at)
			VALUES (?,?,?,?,?,?,'standby','','','',?)`,
			body.WebsiteID, op.ID, body.ToolName, email, password, proxyEndpoint, now)
		if err == nil {
			added++
		} else {
			skipped++
		}
	}
	if added > 0 && strings.EqualFold(body.ToolName, "semrush") {
		go s.autoWakeAccountPool(body.WebsiteID)
	}
	writeJSON(w, 200, map[string]any{"added": added, "skipped": skipped})
}

func (s *server) deleteAccountPool(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	id, _ := strconv.Atoi(r.URL.Query().Get("id"))
	if id <= 0 {
		writeErr(w, 400, "Invalid id")
		return
	}
	where, args := s.poolScopeWhere(op, "")
	qArgs := append([]any{id}, args...)
	_, err := s.db.Exec(`DELETE FROM account_pool WHERE id=? AND `+where, qArgs...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *server) testAccountPool(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	if id <= 0 {
		writeErr(w, 400, "Invalid id")
		return
	}
	where, args := s.poolScopeWhere(op, "")
	qArgs := append([]any{id}, args...)
	var toolName, email, password, proxy string
	var wid int
	err := s.db.QueryRow(`SELECT website_id, tool_name, email, password, proxy FROM account_pool WHERE id=? AND `+where, qArgs...).
		Scan(&wid, &toolName, &email, &password, &proxy)
	if err != nil {
		writeErr(w, 404, "Account not found")
		return
	}
	if strings.ToLower(toolName) != "semrush" {
		writeErr(w, 400, "HTTP auto-login test is currently supported for semrush only")
		return
	}
	res, usedProxy, loginErr := s.semrushLoginWithRotation(wid, email, password, proxy)
	now := time.Now().UTC().Format(time.RFC3339)
	if loginErr != nil {
		coolUntil := ""
		if res.NextStatus == "cooldown" {
			coolUntil = time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)
		}
		_, _ = s.db.Exec(`UPDATE account_pool SET status=?, last_error=?, cooldown_until=?, failed_at=? WHERE id=?`,
			res.NextStatus, res.Message, coolUntil, now, id)
		writeJSON(w, 200, map[string]any{
			"ok":           false,
			"status":       res.NextStatus,
			"message_code": res.MessageCode,
			"message":      res.Message,
		})
		return
	}
	// Mark tested account as standby (with fresh cookie) unless it's already active.
	_, _ = s.db.Exec(`UPDATE account_pool SET cookie=?, cookie_updated_at=?, last_error='', cooldown_until='',
		status=CASE WHEN status='active' THEN 'active' ELSE 'standby' END WHERE id=?`,
		res.Cookie, now, id)
	// The login tries the other saved proxies when the chosen one fails. Say so,
	// so the owner can fix or change the chosen one.
	chosen := normalizeProxyURL("", proxy)
	writeJSON(w, 200, map[string]any{
		"ok":           true,
		"proxy_failed": chosen != "" && usedProxy != chosen,
		"status":       "standby",
		"user_id":      res.UserID,
		"cookie_len":   len(res.Cookie),
	})
}

func (s *server) resolvePoolWebsiteID(websiteID int, host string) int {
	if websiteID > 0 {
		return websiteID
	}
	h := strings.ToLower(strings.TrimSpace(host))
	if i := strings.Index(h, ":"); i >= 0 {
		h = h[:i]
	}
	if h == "" {
		return 0
	}
	var wid int
	_ = s.db.QueryRow(`SELECT id FROM websites WHERE LOWER(domain)=? LIMIT 1`, h).Scan(&wid)
	return wid
}

// poolActiveAccount is what a tool gets to work with. An Auto-Pool account's proxy is
// only for logging in (semrushLoginWithRotation): its cookie is always used directly,
// so Proxy stays empty. A mapped account keeps the proxy chosen for it.
type poolActiveAccount struct {
	ID       int    `json:"id"`
	WebsiteID int   `json:"website_id"`
	ToolName string `json:"tool_name"`
	Email    string `json:"email"`
	Cookie   string `json:"cookie"`
	Proxy    string `json:"proxy"`
	Status   string `json:"status"`
}

func (s *server) activateNextSemrushPool(websiteID int, failedID int, failStatus, failReason string) (poolActiveAccount, []string, error) {
	return s.activateSemrushPool(websiteID, failedID, failStatus, failReason, false)
}

// activateSemrushPool logs in the next waiting account. With fill it adds one
// next to the active ones while the website is below its number of slots;
// without it, an account that is already active is enough.
func (s *server) activateSemrushPool(websiteID int, failedID int, failStatus, failReason string, fill bool) (poolActiveAccount, []string, error) {
	lock := getPoolLock(websiteID, "semrush")
	lock.Lock()
	defer lock.Unlock()

	now := time.Now().UTC().Format(time.RFC3339)
	relogin, late := false, false
	if failedID > 0 && failStatus == poolLoggedOut {
		relogin, late = s.releaseLoggedOutPool(websiteID, failedID, failReason)
	} else if failedID > 0 {
		if failStatus == "" {
			failStatus = "disabled"
		}
		coolUntil := ""
		if failStatus == "cooldown" {
			coolUntil = time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)
		}
		_, _ = s.db.Exec(`UPDATE account_pool SET status=?, last_error=?, cooldown_until=?, failed_at=? WHERE id=? AND website_id=?`,
			failStatus, failReason, coolUntil, now, failedID, websiteID)
	}

	// Re-check if another concurrent request already activated a fresh account.
	var cur poolActiveAccount
	err := s.db.QueryRow(`SELECT id, website_id, tool_name, email, cookie, status
		FROM account_pool WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='active' AND LENGTH(cookie)>0
		ORDER BY id ASC LIMIT 1`, websiteID).
		Scan(&cur.ID, &cur.WebsiteID, &cur.ToolName, &cur.Email, &cur.Cookie, &cur.Status)
	if err == nil && late {
		return cur, nil, nil
	}
	hasActive := err == nil
	target := s.poolActiveTarget(websiteID)
	if hasActive && cur.ID != failedID && (!fill || s.activePoolCount(websiteID) >= target) {
		if failedID > 0 {
			s.recordPoolSemrushLogout(websiteID, failedID, cur.Email, failReason, "", "")
			go s.refillAutoLoginSlots(websiteID)
		}
		return cur, nil, nil
	}

	// Release expired cooldowns back to standby.
	_, _ = s.db.Exec(`UPDATE account_pool SET status='standby', cooldown_until=''
		WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='cooldown' AND cooldown_until <> '' AND cooldown_until <= ?`,
		websiteID, now)

	// Load candidate standby accounts: those with a ready cookie first, so a
	// captcha on somebody else's login does not hold them back.
	rows, err := s.db.Query(`SELECT id, email, password, proxy, cookie, COALESCE(cookie_updated_at,'')
		FROM account_pool
		WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='standby'
		ORDER BY CASE WHEN LENGTH(COALESCE(cookie,''))>0 THEN 0 ELSE 1 END, id ASC`, websiteID)
	if err != nil {
		return poolActiveAccount{}, nil, err
	}
	type cand struct {
		id              int
		email           string
		password        string
		proxy           string
		cookie          string
		cookieUpdatedAt string
	}
	var cands []cand
	for rows.Next() {
		var c cand
		if rows.Scan(&c.id, &c.email, &c.password, &c.proxy, &c.cookie, &c.cookieUpdatedAt) == nil {
			cands = append(cands, c)
		}
	}
	rows.Close()
	if relogin {
		sort.SliceStable(cands, func(i, j int) bool { return cands[i].id == failedID && cands[j].id != failedID })
	}

	var attempts []string
	for _, c := range cands {
		// #2 Pre-Warm: if this standby already has a fresh (<6h) pre-warmed cookie, promote it instantly (<10ms)!
		warmCookie := ""
		if strings.TrimSpace(c.cookie) != "" && c.cookieUpdatedAt != "" {
			if t, perr := time.Parse(time.RFC3339, c.cookieUpdatedAt); perr == nil && time.Since(t) < 6*time.Hour {
				warmCookie = c.cookie
			}
		}
		var finalCookie string
		if warmCookie != "" {
			finalCookie = warmCookie
			attempts = append(attempts, fmt.Sprintf("%s -> active (pre-warmed)", c.email))
		} else {
			res, _, lerr := s.semrushLoginWithRotation(websiteID, c.email, c.password, c.proxy)
			if lerr != nil {
				// If all IPs hit recaptcha, STOP looping immediately so we don't burn remaining good standby accounts!
				if strings.Contains(strings.ToLower(res.Message), "recaptcha") || strings.Contains(strings.ToLower(res.Message), "captcha") || strings.Contains(strings.ToLower(res.Message), "all login proxies") {
					// The account keeps waiting; show why on the page.
					_, _ = s.db.Exec(`UPDATE account_pool SET last_error=? WHERE id=?`, res.Message, c.id)
					go s.notifyPoolStatus(websiteID, "captcha_ip", c.email, "", res.Message)
					if relogin && c.id == failedID {
						attempts = append(attempts, c.email+" -> standby (captcha)")
						continue // another account may have a ready cookie
					}
					return poolActiveAccount{}, attempts, fmt.Errorf("semrush recaptcha triggered on all available IPs (%s) — remaining standby accounts kept safe", res.Message)
				}
				coolUntil := ""
				if res.NextStatus == "cooldown" {
					coolUntil = time.Now().UTC().Add(10 * time.Minute).Format(time.RFC3339)
				}
				_, _ = s.db.Exec(`UPDATE account_pool SET status=?, last_error=?, cooldown_until=?, failed_at=? WHERE id=?`,
					res.NextStatus, res.Message, coolUntil, now, c.id)
				_, _ = s.db.Exec(`INSERT INTO account_pool_events (website_id, tool_name, event_type, from_email, to_email, reason, created_at) VALUES (?,?,?,?,?,?,?)`,
					websiteID, "semrush", "skip_"+res.NextStatus, c.email, "", res.Message, now)
				go s.notifyPoolStatus(websiteID, "skip_"+res.NextStatus, c.email, "", res.Message)
				attempts = append(attempts, fmt.Sprintf("%s -> %s (%s)", c.email, res.NextStatus, res.MessageCode))
				continue
			}
			finalCookie = res.Cookie
			attempts = append(attempts, fmt.Sprintf("%s -> active (uid=%d)", c.email, res.UserID))
		}
		// Make room when all slots are taken, then promote this one.
		s.demoteExtraPoolAccounts(websiteID, c.id)
		_, _ = s.db.Exec(`UPDATE account_pool SET status='active', cookie=?, cookie_updated_at=?, last_used_at=?, last_error='', cooldown_until='', failed_at='' WHERE id=?`,
			finalCookie, now, now, c.id)
		var fromEmail string
		if failedID > 0 {
			_ = s.db.QueryRow(`SELECT email FROM account_pool WHERE id=?`, failedID).Scan(&fromEmail)
		}
		evType := "failover"
		if failedID == 0 {
			evType = "activate"
		} else if failedID == c.id {
			evType = "relogin"
		} else if failStatus == "standby" {
			evType = "manual_switch"
		}
		_, _ = s.db.Exec(`INSERT INTO account_pool_events (website_id, tool_name, event_type, from_email, to_email, reason, created_at) VALUES (?,?,?,?,?,?,?)`,
			websiteID, "semrush", evType, fromEmail, c.email, failReason, now)
		if failedID > 0 {
			s.recordPoolSemrushLogout(websiteID, failedID, c.email, failReason, "", "")
		}
		// Sync active cookie into Mapped Accounts (`accounts` table) so it's visible and poolable!
		s.syncPoolCookieToMappedAccount(websiteID, c.email, finalCookie, now)
		clearPoolExhaustedAlert(websiteID)
		// #1 Telegram alert + #2 Pre-warm next standby in background
		go s.notifyPoolStatus(websiteID, evType, fromEmail, c.email, failReason)
		// Prepare a spare only when all slots are taken: otherwise the same
		// account would be logged in twice, as the spare and for a slot.
		if s.activePoolCount(websiteID) >= target {
			go s.prewarmNextStandby(websiteID)
		} else if !fill {
			go s.refillAutoLoginSlots(websiteID)
		}
		return poolActiveAccount{
			ID:        c.id,
			WebsiteID: websiteID,
			ToolName:  "semrush",
			Email:     c.email,
			Cookie:    finalCookie,
			Status:    "active",
		}, attempts, nil
	}
	if fill && hasActive {
		// The website works, only with fewer accounts than allowed.
		return poolActiveAccount{}, attempts, fmt.Errorf("no waiting account left for another slot")
	}
	go s.notifyPoolStatus(websiteID, "exhausted", "", "", "No working standby accounts left")
	log.Printf("[account-pool] exhausted website_id=%d", websiteID)
	if failedID > 0 {
		s.recordPoolSemrushLogout(websiteID, failedID, "(none)", failReason, "", "")
	}
	return poolActiveAccount{}, attempts, fmt.Errorf("no working standby semrush accounts left")
}

func (s *server) autoWakeAccountPool(websiteID int) {
	if websiteID <= 0 {
		return
	}
	targetActive := s.getAutoLoginSlotLimit(websiteID)
	if targetActive <= 0 {
		return
	}
	if s.activePoolCount(websiteID) < targetActive {
		if err := s.fillAutoLoginSlots(websiteID, "auto_wake_on_add"); err != nil {
			fmt.Printf("[account-pool] auto-wake website=%d: %v\n", websiteID, err)
		}
		return
	}
	// All slots are taken — pre-warm 1 standby if none is warm yet
	var warmStandby int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM account_pool WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='standby' AND LENGTH(cookie)>0`, websiteID).Scan(&warmStandby)
	if warmStandby == 0 {
		s.prewarmNextStandby(websiteID)
	}
}

func (s *server) prewarmNextStandby(websiteID int) {
	var id int
	var email, password, proxy string
	err := s.db.QueryRow(`SELECT id, email, password, proxy FROM account_pool
		WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='standby' AND LENGTH(cookie)=0
		ORDER BY id ASC LIMIT 1`, websiteID).Scan(&id, &email, &password, &proxy)
	if err != nil {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, _, lerr := s.semrushLoginWithRotation(websiteID, email, password, proxy)
	if lerr != nil {
		coolUntil := ""
		if res.NextStatus == "cooldown" {
			coolUntil = time.Now().UTC().Add(30 * time.Minute).Format(time.RFC3339)
		}
		_, _ = s.db.Exec(`UPDATE account_pool SET status=?, last_error=?, cooldown_until=?, failed_at=? WHERE id=?`,
			res.NextStatus, res.Message, coolUntil, now, id)
		return
	}
	_, _ = s.db.Exec(`UPDATE account_pool SET cookie=?, cookie_updated_at=?, last_error='', failed_at='' WHERE id=?`,
		res.Cookie, now, id)
}

func (s *server) notifyPoolStatus(websiteID int, evType, fromEmail, toEmail, reason string) {
	switch evType {
	case "failover", "activate", "manual_switch":
	default:
		if poolRetryQuiet(websiteID) {
			return
		}
	}
	var standbyCount, activeCount, wastedCount, totalCount int
	_ = s.db.QueryRow(`SELECT
		COALESCE(SUM(CASE WHEN status='standby' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status='active' THEN 1 ELSE 0 END), 0),
		COALESCE(SUM(CASE WHEN status IN ('disabled','bad_creds') THEN 1 ELSE 0 END), 0),
		COUNT(*)
		FROM account_pool WHERE website_id=? AND LOWER(tool_name)='semrush'`, websiteID).
		Scan(&standbyCount, &activeCount, &wastedCount, &totalCount)
	var siteName string
	_ = s.db.QueryRow(`SELECT COALESCE(name, domain) FROM websites WHERE id=?`, websiteID).Scan(&siteName)

	var text string
	switch {
	case evType == "no_proxy":
		if !shouldSendPoolAlert(fmt.Sprintf("no_proxy:%d", websiteID), 15*time.Minute) {
			return
		}
		text = fmt.Sprintf("⚠️ [Auto-Pool] %s\nNo active proxy configured!\nDirect server IP login is disabled for resellers.\nFix: Add an active proxy in Proxy Manager to auto-login.\nStandby Waiting: %d",
			siteName, standbyCount)
	case evType == "proxy_failed":
		if !shouldSendPoolAlert(fmt.Sprintf("proxy_failed:%d", websiteID), 15*time.Minute) {
			return
		}
		text = fmt.Sprintf("🛑 [Auto-Pool] %s\nAll saved proxies failed/not working while logging in %s.\nReason: %s\nFix: Update your proxy in Proxy Manager. Standby accounts kept SAFE (%d).",
			siteName, fromEmail, reason, standbyCount)
	case evType == "exhausted":
		if !shouldSendPoolAlert(fmt.Sprintf("exhausted:%d", websiteID), 30*time.Minute) {
			return
		}
		text = fmt.Sprintf("🚨 [Auto-Pool] %s\nStatus: POOL EXHAUSTED\nActive: %d | Standby Left: %d | Wasted: %d | Total: %d",
			siteName, activeCount, standbyCount, wastedCount, totalCount)
	case evType == "captcha_ip":
		if !shouldSendPoolAlert(fmt.Sprintf("captcha:%d", websiteID), 10*time.Minute) {
			return
		}
		text = fmt.Sprintf("🛑 [Auto-Pool] %s\nRecaptcha triggered on login IP while trying %s.\nRemaining standby accounts kept SAFE.\nFix: Add/rotate proxy or wait 5-10 min.\nActive: %d | Standby Left: %d | Wasted: %d | Total: %d",
			siteName, fromEmail, activeCount, standbyCount, wastedCount, totalCount)
	case strings.HasPrefix(evType, "skip_"):
		if !shouldSendPoolAlert(fmt.Sprintf("skip:%d:%s", websiteID, fromEmail), 15*time.Minute) {
			return
		}
		statusLabel := strings.TrimPrefix(evType, "skip_")
		text = fmt.Sprintf("❌ [Auto-Pool] %s\nAccount Failed: %s\nStatus: %s\nReason: %s\nActive: %d | Standby Left: %d | Wasted: %d | Total: %d",
			siteName, fromEmail, statusLabel, reason, activeCount, standbyCount, wastedCount, totalCount)
	case evType == "failover" || evType == "activate" || evType == "manual_switch":
		fromPart := fromEmail
		if fromPart == "" {
			fromPart = "(none)"
		}
		text = fmt.Sprintf("🔄 [Auto-Pool] %s\nEvent: %s\nSwitch: %s → %s\nReason: %s\nActive: %d | Standby Left: %d | Wasted: %d | Total: %d",
			siteName, evType, fromPart, toEmail, reason, activeCount, standbyCount, wastedCount, totalCount)
		if standbyCount < 2 {
			text += "\n⚠️ LOW STOCK: Please add more standby accounts!"
		}
	default:
		return
	}
	var botToken string
	_ = s.db.QueryRow(`SELECT value FROM settings WHERE "key"='bot_token'`).Scan(&botToken)
	botToken = strings.TrimSpace(botToken)
	if botToken == "" {
		return
	}
	rows, err := s.db.Query(`SELECT chat_id FROM telegram_destinations WHERE enabled=1 LIMIT 10`)
	if err != nil {
		return
	}
	defer rows.Close()
	client := &http.Client{Timeout: 8 * time.Second}
	for rows.Next() {
		var chatID string
		if rows.Scan(&chatID) == nil && strings.TrimSpace(chatID) != "" {
			u := fmt.Sprintf("https://api.telegram.org/bot%s/sendMessage?chat_id=%s&text=%s",
				botToken, url.QueryEscape(strings.TrimSpace(chatID)), url.QueryEscape(text))
			resp, rerr := client.Get(u)
			if rerr == nil {
				resp.Body.Close()
			}
		}
	}
}

func (s *server) switchAccountPool(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	var body struct {
		WebsiteID  int    `json:"website_id"`
		ToolName   string `json:"tool_name"`
		MarkStatus string `json:"mark_status"`
		Reason     string `json:"reason"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	if !s.canAccessPoolWebsite(op, body.WebsiteID) {
		writeErr(w, 403, "Website not allowed")
		return
	}
	var curID int
	_ = s.db.QueryRow(`SELECT id FROM account_pool WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='active' LIMIT 1`, body.WebsiteID).Scan(&curID)
	mark := body.MarkStatus
	if mark == "" {
		mark = "standby"
	}
	acc, attempts, err := s.activateNextSemrushPool(body.WebsiteID, curID, mark, body.Reason)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error(), "attempts": attempts})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "account": acc, "attempts": attempts})
}

// activeMappedSemrushAccount uses Mapped Accounts cookies when Auto-Pool is empty.
// Same isolation rule: only this website_id — never another reseller/owner.
func (s *server) activeMappedSemrushAccount(websiteID int) (poolActiveAccount, bool) {
	if websiteID <= 0 {
		return poolActiveAccount{}, false
	}
	var aid int
	var name, rawCookie, proxy string
	err := s.db.QueryRow(`SELECT a.id, a.name, COALESCE(a.cookie,''), COALESCE(NULLIF(a.proxy,''), COALESCE(p.endpoint,''))
		FROM accounts a LEFT JOIN proxies p ON p.id = a.proxy_id
		WHERE a.website_id=? AND LOWER(a.status)='active' AND LENGTH(COALESCE(a.cookie,''))>10
		  AND COALESCE(a.description,'') NOT LIKE 'Active: %'
		ORDER BY a.id ASC LIMIT 1`, websiteID).
		Scan(&aid, &name, &rawCookie, &proxy)
	if err != nil {
		return poolActiveAccount{}, false
	}
	norm := normalizeCookieInput(rawCookie)
	if len(norm) < 10 {
		return poolActiveAccount{}, false
	}
	email := strings.TrimSpace(name)
	if email == "" {
		email = "mapped-account"
	}
	return poolActiveAccount{
		ID:        1000000 + aid,
		WebsiteID: websiteID,
		ToolName:  "semrush",
		Email:     email,
		Cookie:    norm,
		Proxy:     proxy,
		Status:    "active",
	}, true
}

func (s *server) internalPoolActive(w http.ResponseWriter, r *http.Request) {
	wid, _ := strconv.Atoi(r.URL.Query().Get("website_id"))
	wid = s.resolvePoolWebsiteID(wid, r.URL.Query().Get("host"))
	if wid <= 0 {
		writeErr(w, 400, "website_id or host required")
		return
	}
	var cur poolActiveAccount
	err := s.db.QueryRow(`SELECT id, website_id, tool_name, email, cookie, status
		FROM account_pool WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='active' AND LENGTH(cookie)>0
		ORDER BY id ASC LIMIT 1`, wid).
		Scan(&cur.ID, &cur.WebsiteID, &cur.ToolName, &cur.Email, &cur.Cookie, &cur.Status)
	if err == nil {
		s.syncPoolCookieToMappedAccount(wid, cur.Email, cur.Cookie, time.Now().UTC().Format(time.RFC3339))
		writeJSON(w, 200, map[string]any{"ok": true, "account": cur})
		return
	}
	// Mapped Accounts cookie (panel UI) — operators often paste here for reseller sites.
	if mapped, ok := s.activeMappedSemrushAccount(wid); ok {
		writeJSON(w, 200, map[string]any{"ok": true, "account": mapped, "source": "mapped_account"})
		return
	}
	acc, attempts, aerr := s.activateNextSemrushPool(wid, 0, "", "initial_activate")
	if aerr != nil {
		log.Printf("[account-pool] active failed website_id=%d: %v attempts=%v", wid, aerr, attempts)
		writeJSON(w, 503, map[string]any{"ok": false, "error": "no active semrush account configured"})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "account": acc, "attempts": attempts})
}

func (s *server) internalPoolFailover(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WebsiteID       int    `json:"website_id"`
		Host            string `json:"host"`
		FailedAccountID int    `json:"failed_account_id"`
		MarkStatus      string `json:"mark_status"`
		Reason          string `json:"reason"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	wid := s.resolvePoolWebsiteID(body.WebsiteID, body.Host)
	if wid <= 0 {
		writeErr(w, 400, "website_id or host required")
		return
	}
	if body.MarkStatus == "" || body.MarkStatus == "disabled" {
		body.MarkStatus = poolLoggedOut // the tool only sees that the session ended
	}
	acc, attempts, err := s.activateNextSemrushPool(wid, body.FailedAccountID, body.MarkStatus, body.Reason)
	if err != nil {
		if mapped, ok := s.activeMappedSemrushAccount(wid); ok && mapped.ID != body.FailedAccountID {
			writeJSON(w, 200, map[string]any{"ok": true, "account": mapped, "source": "mapped_account", "attempts": attempts})
			return
		}
		log.Printf("[account-pool] failover exhausted website_id=%d: %v", wid, err)
		writeJSON(w, 503, map[string]any{"ok": false, "error": "no active semrush account configured", "attempts": attempts})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "account": acc, "attempts": attempts})
}

func (s *server) accountPoolAccess(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	if op.Role == "master" {
		writeJSON(w, 200, map[string]any{"allowed": true})
		return
	}
	var c int
	// Semrush Auto-Pool only — not Recloud Pool (see recloudPoolAccess).
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM operator_websites ow
		JOIN websites w ON w.id = ow.website_id
		WHERE ow.operator_id = ? AND (
			LOWER(COALESCE(w.kind,'')) = 'auto_pool'
			OR EXISTS (SELECT 1 FROM account_pool ap WHERE ap.website_id = w.id)
		)`, op.ID).Scan(&c)
	writeJSON(w, 200, map[string]any{"allowed": c > 0})
}

func (s *server) accountPoolAnalytics(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	wherePool, argsPool := s.poolScopeWhere(op, "ap")
	whereEv := "1=1"
	var argsEv []any
	if op.Role != "master" {
		whereEv = "e.website_id IN (SELECT website_id FROM operator_websites WHERE operator_id = ?)"
		argsEv = append(argsEv, op.ID)
	}
	if v := strings.TrimSpace(r.URL.Query().Get("website_id")); v != "" && v != "all" {
		if wid, err := strconv.Atoi(v); err == nil && wid > 0 {
			wherePool += " AND ap.website_id = ?"
			argsPool = append(argsPool, wid)
			whereEv += " AND e.website_id = ?"
			argsEv = append(argsEv, wid)
		}
	}
	if op.Role == "master" {
		if v := strings.TrimSpace(r.URL.Query().Get("reseller_id")); v != "" && v != "all" {
			if rid, err := strconv.Atoi(v); err == nil && rid > 0 {
				wherePool += " AND ap.website_id IN (SELECT website_id FROM operator_websites WHERE operator_id = ?)"
				argsPool = append(argsPool, rid)
				whereEv += " AND e.website_id IN (SELECT website_id FROM operator_websites WHERE operator_id = ?)"
				argsEv = append(argsEv, rid)
			}
		}
	}

	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	pageSize, _ := strconv.Atoi(r.URL.Query().Get("page_size"))
	if pageSize < 1 || pageSize > 100 {
		pageSize = 25
	}

	counts := map[string]int{"active": 0, "standby": 0, "disabled": 0, "bad_creds": 0, "cooldown": 0, "total": 0}
	if rows, err := s.db.Query(`SELECT ap.status, COUNT(*) FROM account_pool ap WHERE ap.website_id > 0 AND `+wherePool+` GROUP BY ap.status`, argsPool...); err == nil {
		for rows.Next() {
			var st string
			var cnt int
			if rows.Scan(&st, &cnt) == nil {
				counts[st] = cnt
				counts["total"] += cnt
			}
		}
		rows.Close()
	}

	var totalEvents int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM account_pool_events e WHERE `+whereEv, argsEv...).Scan(&totalEvents)

	events := []map[string]any{}
	qEvArgs := append(append([]any{}, argsEv...), pageSize, (page-1)*pageSize)
	if rows, err := s.db.Query(`SELECT e.id, e.website_id, COALESCE(w.name,''), COALESCE(w.domain,''),
		e.tool_name, e.event_type, e.from_email, e.to_email, e.reason, e.created_at
		FROM account_pool_events e
		LEFT JOIN websites w ON w.id = e.website_id
		WHERE `+whereEv+`
		ORDER BY e.id DESC LIMIT ? OFFSET ?`, qEvArgs...); err == nil {
		for rows.Next() {
			var id, wid int
			var wName, wDom, tool, evType, fromE, toE, reason, createdAt string
			if rows.Scan(&id, &wid, &wName, &wDom, &tool, &evType, &fromE, &toE, &reason, &createdAt) == nil {
				events = append(events, map[string]any{
					"id": id, "website_id": wid, "website_name": wName, "website_domain": wDom,
					"tool_name": tool, "event_type": evType, "from_email": fromE, "to_email": toE,
					"reason": reason, "created_at": createdAt,
				})
			}
		}
		rows.Close()
	}
	writeJSON(w, 200, map[string]any{
		"counts":    counts,
		"events":    events,
		"page":      page,
		"page_size": pageSize,
		"total":     totalEvents,
	})
}

// The login proxy is not copied: the cookie is used without it.
func (s *server) syncPoolCookieToMappedAccount(websiteID int, email, cookie, now string) {
	var accID int
	err := s.db.QueryRow(`SELECT id FROM accounts WHERE website_id=? ORDER BY id ASC LIMIT 1`, websiteID).Scan(&accID)
	desc := "Active: " + email
	if err == nil && accID > 0 {
		// Never overwrite user's custom account name — store active email in description!
		_, _ = s.db.Exec(`UPDATE accounts SET cookie=?, proxy='', proxy_id=0, status='active', description=?, cookie_updated_at=?, last_used_at=? WHERE id=?`,
			cookie, desc, now, now, accID)
		return
	}
	_, _ = s.db.Exec(`INSERT INTO accounts (website_id, name, cookie, user_agent, proxy, status, last_used_at, failure_count, show_limit, description, cookie_updated_at)
		VALUES (?,?,?,?,'','active',?,0,1,?,?)`,
		websiteID, "Semrush Auto-Pool", cookie, semrushDefaultUA, now, desc, now)
}

func (s *server) internalPoolRedeem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token       string `json:"token"`
		ClientIP    string `json:"client_ip"`
		Fingerprint string `json:"fingerprint"`
		UserAgent   string `json:"user_agent"`
	}
	if err := readBody(r, &body); err != nil || strings.TrimSpace(body.Token) == "" {
		writeErr(w, 400, "token required")
		return
	}
	var wid int
	var username, expiresAt string
	err := s.db.QueryRow(`SELECT website_id, username, expires_at FROM access_tokens WHERE token=?`, strings.TrimSpace(body.Token)).
		Scan(&wid, &username, &expiresAt)
	if err != nil {
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "Invalid or already used access link"})
		return
	}
	_, _ = s.db.Exec(`DELETE FROM access_tokens WHERE token=?`, strings.TrimSpace(body.Token))
	if exp, perr := time.Parse(time.RFC3339, expiresAt); perr == nil && time.Now().UTC().After(exp) {
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "Access link expired"})
		return
	}
	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339)
	var durMin int
	_ = s.db.QueryRow(`SELECT session_duration FROM websites WHERE id=?`, wid).Scan(&durMin)
	if durMin <= 0 {
		durMin = 30
	}
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	sessToken := hex.EncodeToString(b)
	sessExp := now.Add(time.Duration(durMin) * time.Minute).Format(time.RFC3339)
	// Single-device login: kick out any previous live session for this user on this website!
	_, _ = s.db.Exec(`DELETE FROM live_sessions WHERE username=? AND website_id=?`, username, wid)
	_, _ = s.db.Exec(`INSERT INTO live_sessions (website_id, session_token, username, client_ip, fingerprint, expires_at, created_at) VALUES (?,?,?,?,?,?,?)`,
		wid, sessToken, username, strings.TrimSpace(body.ClientIP), strings.TrimSpace(body.Fingerprint), sessExp, nowStr)
	// Record login event & check for rapid/recloud access patterns
	ua := strings.TrimSpace(body.UserAgent)
	ip := strings.TrimSpace(body.ClientIP)
	_, _ = s.db.Exec(`INSERT INTO login_events (website_id, username, client_ip, user_agent, logged_in_at) VALUES (?,?,?,?,?)`,
		wid, username, ip, ua, nowStr)
	s.notePoolAccessPattern(wid, username, ip, ua)
	writeJSON(w, 200, map[string]any{
		"ok":            true,
		"session_token": sessToken,
		"username":      username,
		"website_id":    wid,
		"max_age":       durMin * 60,
	})
}

func (s *server) notePoolAccessPattern(wid int, username, ip, ua string) {
	now := time.Now().UTC()
	var same int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM login_events WHERE username=? AND website_id=? AND logged_in_at>=?`,
		username, wid, now.Add(-30*time.Minute).Format(time.RFC3339)).Scan(&same)
	if same >= 4 {
		reason := fmt.Sprintf("Semrush Pro opened %d times in 30 minutes (possible automation/recloud)", same)
		var recent int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM security_events WHERE username=? AND event_type='access_pattern' AND details=? AND created_at>=?`,
			username, reason, now.Add(-30*time.Minute).Format(time.RFC3339)).Scan(&recent)
		if recent == 0 {
			_, _ = s.db.Exec(`INSERT INTO security_events (website_id, username, client_ip, event_type, attempted_url, details, user_agent, created_at) VALUES (?,?,?,?,?,?,?,?)`,
				wid, username, ip, "access_pattern", "/access", reason, ua, now.Format(time.RFC3339))
		}
	}
}

func (s *server) recordPoolCookieShare(wid int, username, ip, attemptedURL, details, ua, sessToken string) {
	_, _ = s.db.Exec(`DELETE FROM live_sessions WHERE session_token=?`, sessToken)
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`INSERT INTO security_events (website_id, username, client_ip, event_type, attempted_url, details, user_agent, created_at) VALUES (?,?,?,?,?,?,?,?)`,
		wid, username, ip, "cookie_share", attemptedURL, details, ua, now)
}

func (s *server) internalPoolBindDevice(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionToken string `json:"session_token"`
		DeviceProof  string `json:"device_proof"`
		ClientIP     string `json:"client_ip"`
		UserAgent    string `json:"user_agent"`
	}
	if err := readBody(r, &body); err != nil || strings.TrimSpace(body.SessionToken) == "" || strings.TrimSpace(body.DeviceProof) == "" {
		writeJSON(w, 400, map[string]any{"ok": false, "reason": "Missing session or device proof"})
		return
	}
	tok := strings.TrimSpace(body.SessionToken)
	proof := strings.TrimSpace(body.DeviceProof)
	var wid int
	var username, ip, fp string
	err := s.db.QueryRow(`SELECT website_id, username, client_ip, fingerprint FROM live_sessions WHERE session_token=?`, tok).
		Scan(&wid, &username, &ip, &fp)
	if err != nil {
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "Session ended"})
		return
	}
	// Stored fingerprint format: "<hdrFP>" initially, upgraded to "<hdrFP>|<deviceProof>" on bind.
	if parts := strings.SplitN(fp, "|", 2); len(parts) == 2 && parts[1] != "" {
		if parts[1] != proof {
			s.recordPoolCookieShare(wid, username, strings.TrimSpace(body.ClientIP), "/__pro_device_bind",
				"Copied the session cookie into another browser (device proof mismatch). Both browsers were signed out.",
				strings.TrimSpace(body.UserAgent), tok)
			writeJSON(w, 403, map[string]any{"ok": false, "reason": "Device mismatch — cookie sharing blocked"})
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	}
	newFP := fp + "|" + proof
	_, _ = s.db.Exec(`UPDATE live_sessions SET fingerprint=? WHERE session_token=?`, newFP, tok)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *server) internalPoolCheckSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionToken string `json:"session_token"`
		ClientIP     string `json:"client_ip"`
		Fingerprint  string `json:"fingerprint"`
		DeviceProof  string `json:"device_proof"`
		AttemptedURL string `json:"attempted_url"`
		UserAgent    string `json:"user_agent"`
	}
	if err := readBody(r, &body); err != nil || strings.TrimSpace(body.SessionToken) == "" {
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "Missing session"})
		return
	}
	tok := strings.TrimSpace(body.SessionToken)
	var wid int
	var username, ip, fp, expiresAt string
	err := s.db.QueryRow(`SELECT website_id, username, client_ip, fingerprint, expires_at FROM live_sessions WHERE session_token=?`, tok).
		Scan(&wid, &username, &ip, &fp, &expiresAt)
	if err != nil {
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "Session ended (expired or logged in from another device)"})
		return
	}
	if exp, perr := time.Parse(time.RFC3339, expiresAt); perr == nil && time.Now().UTC().After(exp) {
		_, _ = s.db.Exec(`DELETE FROM live_sessions WHERE session_token=?`, tok)
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "Session expired"})
		return
	}
	hdrFP := fp
	storedProof := ""
	if parts := strings.SplitN(fp, "|", 2); len(parts) == 2 {
		hdrFP = parts[0]
		storedProof = parts[1]
	}
	if hdrFP != "" && body.Fingerprint != "" && hdrFP != body.Fingerprint {
		s.recordPoolCookieShare(wid, username, strings.TrimSpace(body.ClientIP), strings.TrimSpace(body.AttemptedURL),
			"Device fingerprint mismatch — session cookie copied to another browser. Both browsers were signed out.",
			strings.TrimSpace(body.UserAgent), tok)
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "Device fingerprint mismatch — cookie sharing blocked"})
		return
	}
	if storedProof != "" && body.DeviceProof != "" && storedProof != body.DeviceProof {
		s.recordPoolCookieShare(wid, username, strings.TrimSpace(body.ClientIP), strings.TrimSpace(body.AttemptedURL),
			"Copied the session cookie into another browser (device proof mismatch). Both browsers were signed out.",
			strings.TrimSpace(body.UserAgent), tok)
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "Cookie sharing detected — both browsers were signed out"})
		return
	}
	if ip != "" && body.ClientIP != "" && ip != body.ClientIP {
		s.recordPoolCookieShare(wid, username, strings.TrimSpace(body.ClientIP), strings.TrimSpace(body.AttemptedURL),
			fmt.Sprintf("IP address changed mid-session (%s -> %s) — possible cookie sharing/recloud. Session terminated.", ip, strings.TrimSpace(body.ClientIP)),
			strings.TrimSpace(body.UserAgent), tok)
		writeJSON(w, 403, map[string]any{"ok": false, "reason": "IP address changed — session blocked"})
		return
	}
	var limitsRaw string
	_ = s.db.QueryRow(`SELECT COALESCE(default_limits_json,'{}') FROM websites WHERE id=?`, wid).Scan(&limitsRaw)
	perDay, perMin := -1, -1
	limMap := map[string]int{}
	if json.Unmarshal([]byte(limitsRaw), &limMap) == nil {
		if v, ok := limMap["credits"]; ok {
			perDay = v
		} else if v, ok := limMap["daily_limit"]; ok {
			perDay = v
		}
		if v, ok := limMap["per_min_limit"]; ok {
			perMin = v
		}
	}
	dayUsed := 0
	// Default showLimit comes from mapped account's show_limit (defaults to true if no account row).
	showLimit := true
	var accShow int
	if s.db.QueryRow(`SELECT COALESCE(show_limit, 1) FROM accounts WHERE website_id=? ORDER BY id ASC LIMIT 1`, wid).Scan(&accShow) == nil {
		showLimit = accShow == 1
	}
	var userID int
	var limVis string
	if s.db.QueryRow(`SELECT id, COALESCE(limit_visibility,'') FROM panel_users WHERE website_id=? AND username=?`, wid, username).Scan(&userID, &limVis) == nil && userID > 0 {
		switch strings.ToLower(strings.TrimSpace(limVis)) {
		case "show":
			showLimit = true
		case "hide":
			showLimit = false
		}
		if mrows, merr := s.db.Query(`SELECT "key", used, "limit" FROM user_meters WHERE user_id=?`, userID); merr == nil {
			for mrows.Next() {
				var k string
				var u, lim int
				if mrows.Scan(&k, &u, &lim) == nil {
					if k == "credits" {
						dayUsed = u
						perDay = lim
					} else if k == "per_min_limit" {
						perMin = lim
					}
				}
			}
			mrows.Close()
		}
	}
	writeJSON(w, 200, map[string]any{
		"ok":            true,
		"website_id":    wid,
		"username":      username,
		"day_used":      dayUsed,
		"per_day_limit": perDay,
		"per_min_limit": perMin,
		"show_limit":    showLimit,
	})
}

func (s *server) internalPoolRecordUsage(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WebsiteID  int    `json:"website_id"`
		Username   string `json:"username"`
		TargetPath string `json:"target_path"`
		Action     string `json:"action"`
		PerDay     int    `json:"per_day_limit"`
	}
	if err := readBody(r, &body); err != nil || body.WebsiteID <= 0 || strings.TrimSpace(body.Username) == "" {
		writeErr(w, 400, "invalid usage payload")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	action := strings.TrimSpace(body.Action)
	if action == "" {
		action = "search"
	}
	_, _ = s.db.Exec(`INSERT INTO usage_events (website_id, username, limit_key, limit_label, reset_days, action, target_path, amount, timestamp)
		VALUES (?, ?, 'credits', 'Credits', 1, ?, ?, 1, ?)`,
		body.WebsiteID, strings.TrimSpace(body.Username), action, strings.TrimSpace(body.TargetPath), now)

	// Ensure panel_users row and increment user_meters so it shows in Limits page too
	var userID int
	err := s.db.QueryRow(`SELECT id FROM panel_users WHERE website_id=? AND username=?`, body.WebsiteID, strings.TrimSpace(body.Username)).Scan(&userID)
	if err != nil {
		res, ierr := s.db.Exec(`INSERT INTO panel_users (website_id, username, status) VALUES (?, ?, 'active')`, body.WebsiteID, strings.TrimSpace(body.Username))
		if ierr == nil {
			id64, _ := res.LastInsertId()
			userID = int(id64)
		}
	}
	if userID > 0 {
		var meterID int
		if s.db.QueryRow(`SELECT id FROM user_meters WHERE user_id=? AND "key"='credits'`, userID).Scan(&meterID) == nil && meterID > 0 {
			_, _ = s.db.Exec(`UPDATE user_meters SET used = used + 1 WHERE id=?`, meterID)
		} else {
			lim := body.PerDay
			if lim == 0 {
				lim = -1
			}
			_, _ = s.db.Exec(`INSERT INTO user_meters (user_id, "key", label, reset_days, used, "limit", is_custom, period_start) VALUES (?, 'credits', 'Credits', 1, 1, ?, 0, ?)`,
				userID, lim, now[:10])
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}
