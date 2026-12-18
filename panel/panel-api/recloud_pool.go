package main

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"panel-api/automation"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	recloudAutoMu       sync.Mutex
	recloudAutoInFlight = map[int]bool{}
)

func ensureRecloudPoolTable(db *sql.DB, isMySQL bool) {
	if isMySQL {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS recloud_pool_slots (
			id INT PRIMARY KEY AUTO_INCREMENT,
			website_id INT NOT NULL DEFAULT 0,
			label VARCHAR(120) NOT NULL DEFAULT '',
			upstream_url VARCHAR(512) NOT NULL DEFAULT '',
			cookie MEDIUMTEXT NOT NULL,
			proxy VARCHAR(255) NOT NULL DEFAULT '',
			automation_job_id INT NOT NULL DEFAULT 0,
			status VARCHAR(32) NOT NULL DEFAULT 'healthy',
			last_error TEXT NOT NULL,
			active_users INT NOT NULL DEFAULT 0,
			cooldown_until VARCHAR(64) NOT NULL DEFAULT '',
			last_checked_at VARCHAR(64) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL DEFAULT '',
			INDEX idx_rcp_site_status (website_id, status)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
		_, _ = db.Exec(`ALTER TABLE recloud_pool_slots ADD COLUMN cooldown_until VARCHAR(64) NOT NULL DEFAULT ''`)
		_, _ = db.Exec(`ALTER TABLE recloud_pool_slots ADD COLUMN pool_group VARCHAR(64) NOT NULL DEFAULT ''`)
		_, _ = db.Exec(`ALTER TABLE recloud_pool_slots ADD COLUMN pool_source_id INT NOT NULL DEFAULT 0`)
		_, _ = db.Exec(`ALTER TABLE live_sessions ADD COLUMN assigned_slot_label VARCHAR(120) NOT NULL DEFAULT ''`)
		return
	}
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS recloud_pool_slots (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		website_id INTEGER NOT NULL DEFAULT 0,
		label TEXT NOT NULL DEFAULT '',
		upstream_url TEXT NOT NULL DEFAULT '',
		cookie TEXT NOT NULL DEFAULT '',
		proxy TEXT NOT NULL DEFAULT '',
		automation_job_id INTEGER NOT NULL DEFAULT 0,
		pool_group TEXT NOT NULL DEFAULT '',
		pool_source_id INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL DEFAULT 'healthy',
		last_error TEXT NOT NULL DEFAULT '',
		active_users INTEGER NOT NULL DEFAULT 0,
		cooldown_until TEXT NOT NULL DEFAULT '',
		last_checked_at TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT ''
	)`)
	_, _ = db.Exec(`ALTER TABLE recloud_pool_slots ADD COLUMN cooldown_until TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE recloud_pool_slots ADD COLUMN pool_group TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`ALTER TABLE recloud_pool_slots ADD COLUMN pool_source_id INTEGER NOT NULL DEFAULT 0`)
	_, _ = db.Exec(`ALTER TABLE live_sessions ADD COLUMN assigned_slot_label TEXT NOT NULL DEFAULT ''`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_rcp_site_status ON recloud_pool_slots(website_id, status)`)
}

func normalizeUpstreamURL(raw string) string {
	u := strings.TrimSpace(raw)
	if u == "" {
		return ""
	}
	if !strings.HasPrefix(u, "http://") && !strings.HasPrefix(u, "https://") {
		u = "https://" + u
	}
	return strings.TrimRight(u, "/")
}

func (s *server) recloudPoolAccess(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	if op.Role == "master" {
		writeJSON(w, 200, map[string]any{"allowed": true})
		return
	}
	var c int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM operator_websites ow
		JOIN websites w ON w.id = ow.website_id
		WHERE ow.operator_id = ? AND (
			LOWER(COALESCE(w.kind,'')) = 'recloud_pool'
			OR EXISTS (SELECT 1 FROM recloud_pool_slots rp WHERE rp.website_id = w.id)
		)`, op.ID).Scan(&c)
	writeJSON(w, 200, map[string]any{"allowed": c > 0})
}

func (s *server) listRecloudPool(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	where, args := s.scope(op, "rp.website_id")
	if widStr := strings.TrimSpace(r.URL.Query().Get("website_id")); widStr != "" && widStr != "all" {
		if wid, err := strconv.Atoi(widStr); err == nil && wid > 0 {
			where += " AND rp.website_id = ?"
			args = append(args, wid)
		}
	}
	rows, err := s.db.Query(`SELECT rp.id, rp.website_id, COALESCE(w.name,''), COALESCE(w.domain,''),
		rp.label, rp.upstream_url, LENGTH(COALESCE(rp.cookie,'')), rp.proxy, rp.automation_job_id,
		COALESCE(rp.pool_group,''), COALESCE(rp.pool_source_id,0), COALESCE(src.label,''),
		(SELECT COUNT(*) FROM recloud_pool_slots c WHERE c.pool_source_id = rp.id),
		rp.status, rp.last_error, rp.active_users, COALESCE(rp.cooldown_until,''), rp.last_checked_at, rp.created_at
		FROM recloud_pool_slots rp
		LEFT JOIN websites w ON w.id = rp.website_id
		LEFT JOIN recloud_pool_slots src ON src.id = rp.pool_source_id
		WHERE `+where+` ORDER BY rp.website_id ASC, rp.id ASC`, args...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	items := []map[string]any{}
	for rows.Next() {
		var id, wid, cookieLen, jobID, poolSourceID, pooledCount, activeUsers int
		var wName, wDomain, label, upURL, proxy, poolGroup, poolSourceLabel, status, lastErr, cooldownUntil, lastChecked, createdAt string
		if rows.Scan(&id, &wid, &wName, &wDomain, &label, &upURL, &cookieLen, &proxy, &jobID, &poolGroup, &poolSourceID, &poolSourceLabel, &pooledCount, &status, &lastErr, &activeUsers, &cooldownUntil, &lastChecked, &createdAt) == nil {
			items = append(items, map[string]any{
				"id":                id,
				"website_id":        wid,
				"website_name":      wName,
				"website_domain":    wDomain,
				"label":             label,
				"upstream_url":      upURL,
				"has_cookie":        cookieLen > 10,
				"cookie_len":        cookieLen,
				"proxy":             proxy,
				"automation_job_id": jobID,
				"pool_group":        poolGroup,
				"pool_source_id":    poolSourceID,
				"pool_source_label": poolSourceLabel,
				"pooled_count":      pooledCount,
				"status":            status,
				"last_error":        lastErr,
				"active_users":      activeUsers,
				"cooldown_until":    cooldownUntil,
				"last_checked_at":   lastChecked,
				"created_at":        createdAt,
			})
		}
	}
	rows.Close()
	// Also return recloud_pool websites for dropdown
	wWhere, wArgs := s.scope(op, "id")
	wWhere += ` AND (LOWER(COALESCE(kind,'')) = 'recloud_pool' OR EXISTS (SELECT 1 FROM recloud_pool_slots rp WHERE rp.website_id = websites.id))`
	wRows, _ := s.db.Query(`SELECT id, name, domain FROM websites WHERE `+wWhere+` ORDER BY name ASC`, wArgs...)
	websites := []map[string]any{}
	if wRows != nil {
		for wRows.Next() {
			var id int
			var name, dom string
			if wRows.Scan(&id, &name, &dom) == nil {
				websites = append(websites, map[string]any{"id": id, "name": name, "domain": dom})
			}
		}
		wRows.Close()
	}
	// Also return automation tool jobs for linking dropdown
	s.ensureAutomationTables()
	jRows, _ := s.db.Query(`SELECT id, name, provider, COALESCE(job_kind,'tool'), interval_minutes, enabled FROM automation_jobs WHERE COALESCE(job_kind,'tool')='tool' ORDER BY name ASC`)
	autoJobs := []map[string]any{}
	if jRows != nil {
		for jRows.Next() {
			var jid, iv, en int
			var jname, jprov, jkind string
			if jRows.Scan(&jid, &jname, &jprov, &jkind, &iv, &en) == nil {
				autoJobs = append(autoJobs, map[string]any{
					"id":               jid,
					"name":             jname,
					"provider":         jprov,
					"job_kind":         jkind,
					"interval_minutes": iv,
					"enabled":          en == 1,
				})
			}
		}
		jRows.Close()
	}
	writeJSON(w, 200, map[string]any{"items": items, "websites": websites, "automation_jobs": autoJobs})
}

func (s *server) saveRecloudPoolSlot(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	var body struct {
		ID              int    `json:"id"`
		WebsiteID       int    `json:"website_id"`
		Label           string `json:"label"`
		UpstreamURL     string `json:"upstream_url"`
		Cookie          string `json:"cookie"`
		Proxy           string `json:"proxy"`
		AutomationJobID int    `json:"automation_job_id"`
		PoolGroup       string `json:"pool_group"`
		PoolSourceID    int    `json:"pool_source_id"`
		Status          string `json:"status"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if body.WebsiteID <= 0 || !s.canAccessPoolWebsite(op, body.WebsiteID) {
		writeErr(w, 403, "invalid or forbidden website_id")
		return
	}
	upURL := normalizeUpstreamURL(body.UpstreamURL)
	if upURL == "" {
		writeErr(w, 400, "upstream_url is required")
		return
	}
	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = upURL
	}
	status := strings.TrimSpace(body.Status)
	if status == "" {
		status = "healthy"
	}
	poolGroup := strings.TrimSpace(body.PoolGroup)
	poolSourceID := body.PoolSourceID
	if poolSourceID == body.ID {
		poolSourceID = 0
	}
	// Resellers may update cookie/URL/status but cannot re-link pool source or automation jobs.
	if op.Role != "master" && body.ID > 0 {
		var existingJob, existingSrc int
		var existingGroup string
		_ = s.db.QueryRow(`SELECT automation_job_id, COALESCE(pool_source_id,0), COALESCE(pool_group,'') FROM recloud_pool_slots WHERE id=? AND website_id=?`,
			body.ID, body.WebsiteID).Scan(&existingJob, &existingSrc, &existingGroup)
		body.AutomationJobID = existingJob
		poolSourceID = existingSrc
		poolGroup = existingGroup
	}
	now := time.Now().UTC().Format(time.RFC3339)
	if body.ID > 0 {
		cookieToSave := strings.TrimSpace(body.Cookie)
		if cookieToSave == "" && poolSourceID > 0 {
			// Immediately inherit current cookie from the selected pool source server
			_ = s.db.QueryRow(`SELECT COALESCE(cookie,'') FROM recloud_pool_slots WHERE id=? AND website_id=?`, poolSourceID, body.WebsiteID).Scan(&cookieToSave)
		}
		if cookieToSave != "" {
			_, err := s.db.Exec(`UPDATE recloud_pool_slots SET label=?, upstream_url=?, cookie=?, proxy=?, automation_job_id=?, pool_group=?, pool_source_id=?, status='healthy', last_error='', cooldown_until='', last_checked_at=? WHERE id=? AND website_id=?`,
				label, upURL, cookieToSave, strings.TrimSpace(body.Proxy), body.AutomationJobID, poolGroup, poolSourceID, now, body.ID, body.WebsiteID)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			// Propagate fresh cookie to all servers pooled to this server
			_, _ = s.db.Exec(`UPDATE recloud_pool_slots SET cookie=?, status='healthy', last_error='', cooldown_until='', last_checked_at=? WHERE website_id=? AND pool_source_id=?`,
				cookieToSave, now, body.WebsiteID, body.ID)
		} else {
			_, err := s.db.Exec(`UPDATE recloud_pool_slots SET label=?, upstream_url=?, proxy=?, automation_job_id=?, pool_group=?, pool_source_id=?, status=?, last_error=CASE WHEN ?='healthy' THEN '' ELSE last_error END, last_checked_at=? WHERE id=? AND website_id=?`,
				label, upURL, strings.TrimSpace(body.Proxy), body.AutomationJobID, poolGroup, poolSourceID, status, status, now, body.ID, body.WebsiteID)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "id": body.ID})
		return
	}
	cookieToSave := strings.TrimSpace(body.Cookie)
	if cookieToSave == "" && poolSourceID > 0 {
		_ = s.db.QueryRow(`SELECT COALESCE(cookie,'') FROM recloud_pool_slots WHERE id=? AND website_id=?`, poolSourceID, body.WebsiteID).Scan(&cookieToSave)
	}
	res, err := s.db.Exec(`INSERT INTO recloud_pool_slots (website_id, label, upstream_url, cookie, proxy, automation_job_id, pool_group, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
		VALUES (?,?,?,?,?,?,?,?,?,'',0,?,?)`,
		body.WebsiteID, label, upURL, cookieToSave, strings.TrimSpace(body.Proxy), body.AutomationJobID, poolGroup, poolSourceID, status, now, now)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	id64, _ := res.LastInsertId()
	writeJSON(w, 200, map[string]any{"ok": true, "id": id64})
}

func (s *server) getRecloudPoolSlotCookie(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	if id <= 0 {
		writeErr(w, 400, "invalid id")
		return
	}
	var cookie string
	if err := s.db.QueryRow(`SELECT COALESCE(cookie,'') FROM recloud_pool_slots WHERE id=?`, id).Scan(&cookie); err != nil {
		writeErr(w, 404, "not found")
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "cookie": cookie})
}

func (s *server) deleteRecloudPoolSlot(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	if id <= 0 {
		writeErr(w, 400, "invalid id")
		return
	}
	var wid int
	if err := s.db.QueryRow(`SELECT website_id FROM recloud_pool_slots WHERE id=?`, id).Scan(&wid); err != nil {
		writeErr(w, 404, "not found")
		return
	}
	if !s.canAccessPoolWebsite(op, wid) {
		writeErr(w, 403, "forbidden")
		return
	}
	var pooledCount int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM recloud_pool_slots WHERE pool_source_id=?`, id).Scan(&pooledCount)
	if pooledCount > 0 {
		writeErr(w, 400, fmt.Sprintf("Cannot delete: %d other server(s) share cookies from this server. Unlink them first.", pooledCount))
		return
	}
	_, _ = s.db.Exec(`DELETE FROM recloud_pool_slots WHERE id=?`, id)
	s.renumberRecloudPoolLabels(wid)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *server) renumberRecloudPoolLabels(websiteID int) {
	rows, err := s.db.Query(`SELECT id, label, COALESCE(pool_group,'') FROM recloud_pool_slots WHERE website_id=? ORDER BY id ASC`, websiteID)
	if err != nil {
		return
	}
	type pair struct {
		id    int
		label string
		group string
	}
	var list []pair
	for rows.Next() {
		var p pair
		if rows.Scan(&p.id, &p.label, &p.group) == nil {
			list = append(list, p)
		}
	}
	rows.Close()
	seq := 1
	for _, p := range list {
		trimmed := strings.TrimSpace(p.label)
		if !strings.HasPrefix(trimmed, "Server ") {
			continue
		}
		// Provider-bound slots (seoshope_acct_N, amz_sr02, …) keep fixed labels so
		// add/delete of other servers never renumbers the mapping operators rely on.
		if strings.TrimSpace(p.group) != "" {
			continue
		}
		newLabel := fmt.Sprintf("Server %d", seq)
		if trimmed != newLabel {
			_, _ = s.db.Exec(`UPDATE recloud_pool_slots SET label=? WHERE id=?`, newLabel, p.id)
		}
		seq++
	}
}

func (s *server) internalRecloudPoolSlots(w http.ResponseWriter, r *http.Request) {
	wid, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("website_id")))
	if wid <= 0 {
		host := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("host")))
		if host != "" {
			_ = s.db.QueryRow(`SELECT id FROM websites WHERE LOWER(TRIM(domain))=? LIMIT 1`, host).Scan(&wid)
		}
	}
	if wid <= 0 {
		writeErr(w, 400, "website_id or host required")
		return
	}
	// Cooldown slots recover automatically via the 30s silent background prober once actually working
	rows, err := s.db.Query(`SELECT id, label, upstream_url, cookie, proxy, automation_job_id, status, active_users
		FROM recloud_pool_slots
		WHERE website_id=? AND status='healthy' AND TRIM(COALESCE(cookie,'')) <> ''
		ORDER BY active_users ASC, id ASC`, wid)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	slots := []map[string]any{}
	for rows.Next() {
		var id, jobID, activeUsers int
		var label, upURL, cookie, proxy, status string
		if rows.Scan(&id, &label, &upURL, &cookie, &proxy, &jobID, &status, &activeUsers) == nil {
			slots = append(slots, map[string]any{
				"id":                id,
				"label":             label,
				"upstream_url":      upURL,
				"cookie":            cookie,
				"proxy":             proxy,
				"automation_job_id": jobID,
				"status":            status,
				"active_users":      activeUsers,
			})
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "website_id": wid, "slots": slots})
}

// internalRecloudPoolSlot returns one slot by id even when status is cooldown/down,
// so a user who manually picked that server can keep using it until they log out.
func (s *server) internalRecloudPoolSlot(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("id")))
	if id <= 0 {
		writeErr(w, 400, "id required")
		return
	}
	var label, upURL, cookie, proxy, status string
	var jobID, activeUsers int
	err := s.db.QueryRow(`SELECT label, upstream_url, cookie, proxy, automation_job_id, status, active_users
		FROM recloud_pool_slots WHERE id=?`, id).
		Scan(&label, &upURL, &cookie, &proxy, &jobID, &status, &activeUsers)
	if err != nil {
		writeJSON(w, 404, map[string]any{"ok": false, "error": "slot not found"})
		return
	}
	if strings.TrimSpace(cookie) == "" {
		writeJSON(w, 404, map[string]any{"ok": false, "error": "slot has no cookie"})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true,
		"slot": map[string]any{
			"id":                id,
			"label":             label,
			"upstream_url":      upURL,
			"cookie":            cookie,
			"proxy":             proxy,
			"automation_job_id": jobID,
			"status":            status,
			"active_users":      activeUsers,
		},
	})
}

func (s *server) internalRecloudPoolBindSessionSlot(w http.ResponseWriter, r *http.Request) {
	var body struct {
		SessionToken string `json:"session_token"`
		SlotID       int    `json:"slot_id"`
		Label        string `json:"label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	tok := strings.TrimSpace(body.SessionToken)
	label := strings.TrimSpace(body.Label)
	if tok == "" {
		writeErr(w, 400, "session_token required")
		return
	}
	if label == "" && body.SlotID > 0 {
		_ = s.db.QueryRow(`SELECT label FROM recloud_pool_slots WHERE id=?`, body.SlotID).Scan(&label)
		label = strings.TrimSpace(label)
	}
	if label == "" {
		writeErr(w, 400, "label or slot_id required")
		return
	}
	res, err := s.db.Exec(`UPDATE live_sessions SET assigned_slot_label=? WHERE session_token=?`, label, tok)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	n, _ := res.RowsAffected()
	writeJSON(w, 200, map[string]any{"ok": true, "updated": n > 0, "label": label})
}

func (s *server) internalRecloudPoolFailover(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WebsiteID int    `json:"website_id"`
		SlotID    int    `json:"slot_id"`
		Kind      string `json:"kind"` // "upstream_logged_out" (10m temp cooldown, no automation) vs "provider_expired" (down/refreshing)
		Reason    string `json:"reason"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.SlotID <= 0 {
		writeErr(w, 400, "slot_id required")
		return
	}
	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339)
	var wid, jobID, poolSourceID int
	var label string
	_ = s.db.QueryRow(`SELECT website_id, label, automation_job_id, COALESCE(pool_source_id,0) FROM recloud_pool_slots WHERE id=?`, body.SlotID).Scan(&wid, &label, &jobID, &poolSourceID)
	if wid <= 0 {
		wid = body.WebsiteID
	}
	// If this server is pooled to another source server, inherit the source server's automation_job_id!
	if jobID <= 0 && poolSourceID > 0 {
		_ = s.db.QueryRow(`SELECT automation_job_id FROM recloud_pool_slots WHERE id=?`, poolSourceID).Scan(&jobID)
	}
	kind := strings.TrimSpace(body.Kind)
	// Semrush-side issues (guest logout OR "Please try with another server") → cooldown only.
	// Never trigger provider cookie automation for these — 30s silent recheck recovers the slot.
	familyRoot := body.SlotID
	if poolSourceID > 0 {
		familyRoot = poolSourceID
	}
	if strings.EqualFold(kind, "upstream_logged_out") {
		errMsg := humanizeRecloudError("upstream_logged_out", body.Reason)
		// Semrush "try another server" is per recloud account — cool down the whole cookie family
		// (source + pooled followers) so we don't bounce Server 2 → 3 → 4 on the same busy LB.
		_, _ = s.db.Exec(`UPDATE recloud_pool_slots SET status='cooldown', cooldown_until='', last_error=?, last_checked_at=?
			WHERE website_id=? AND (id=? OR id=? OR COALESCE(pool_source_id,0)=?)`,
			errMsg, now, wid, body.SlotID, familyRoot, familyRoot)
	} else {
		// provider_expired = recloud/provider cookie dead (Nox/Azad/Amz/Seoshope session).
		// Pooled followers inherit source automation_job_id above.
		if jobID > 0 {
			s.markRecloudPoolRefreshingForTrigger(body.SlotID, poolSourceID)
			go s.triggerRecloudSlotAutomation(jobID, body.SlotID)
		} else {
			errMsg := humanizeRecloudError("provider_expired", body.Reason)
			_, _ = s.db.Exec(`UPDATE recloud_pool_slots SET status='down', cooldown_until='', last_error=?, last_checked_at=? WHERE id=?`,
				errMsg, now, body.SlotID)
		}
	}

	// Return next healthy slot from a different cookie family (skip busy Azad/Nox siblings).
	var nextID int
	var nextLabel, nextURL, nextCookie, nextProxy string
	err := s.db.QueryRow(`SELECT id, label, upstream_url, cookie, proxy
		FROM recloud_pool_slots
		WHERE website_id=? AND status='healthy' AND TRIM(COALESCE(cookie,'')) <> ''
		  AND id<>? AND id<>?
		  AND COALESCE(pool_source_id,0)<>?
		ORDER BY active_users ASC, id ASC LIMIT 1`, wid, body.SlotID, familyRoot, familyRoot).
		Scan(&nextID, &nextLabel, &nextURL, &nextCookie, &nextProxy)
	if err != nil && jobID > 0 {
		// No other healthy slot available right now — wait up to 8s for on-demand refresh to complete!
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			time.Sleep(500 * time.Millisecond)
			err = s.db.QueryRow(`SELECT id, label, upstream_url, cookie, proxy
				FROM recloud_pool_slots
				WHERE website_id=? AND status='healthy' AND TRIM(COALESCE(cookie,'')) <> ''
				  AND id<>? AND id<>?
				  AND COALESCE(pool_source_id,0)<>?
				ORDER BY active_users ASC, id ASC LIMIT 1`, wid, body.SlotID, familyRoot, familyRoot).
				Scan(&nextID, &nextLabel, &nextURL, &nextCookie, &nextProxy)
			if err == nil {
				break
			}
		}
	}
	if err != nil {
		writeJSON(w, 503, map[string]any{"ok": false, "error": "no healthy recloud slots left"})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true,
		"slot": map[string]any{
			"id":           nextID,
			"label":        nextLabel,
			"upstream_url": nextURL,
			"cookie":       nextCookie,
			"proxy":        nextProxy,
		},
	})
}

func humanizeRecloudError(kind, raw string) string {
	r := strings.TrimSpace(raw)
	r = strings.TrimPrefix(r, "manual_switch_check:")
	r = strings.TrimPrefix(r, "temp_cooldown_10m:")
	r = strings.TrimSpace(r)
	low := strings.ToLower(r)

	if strings.Contains(low, "server_under_maintenance") || strings.Contains(low, "under maintenance") ||
		strings.Contains(low, "try_another_server") || strings.Contains(low, "try with another server") ||
		strings.Contains(low, "semrush_busy") {
		return "Semrush Server Busy / Maintenance (silent auto-check every 30s)"
	}
	if kind == "upstream_logged_out" || strings.Contains(low, "semrush_") || strings.Contains(low, "register to get") || strings.Contains(low, "logged_out") {
		return "Semrush Logged Out (silent auto-check every 30s)"
	}
	if strings.HasPrefix(low, "redirect_auth:") || strings.HasPrefix(low, "redirect_external:") {
		idx := strings.Index(r, ":")
		target := ""
		if idx != -1 {
			target = strings.TrimSpace(r[idx+1:])
		}
		if u, err := url.Parse(target); err == nil && u.Host != "" {
			return fmt.Sprintf("Provider Cookie Expired (redirected to %s%s — update cookie)", u.Host, u.Path)
		}
		return "Provider Cookie Expired (redirected to provider login — update cookie)"
	}
	if strings.Contains(low, "session expired") || strings.Contains(low, "access again from dashboard") || strings.Contains(low, "amember") || strings.Contains(low, "protect/new-rewrite") {
		return "Provider Cookie Expired (provider showed session expired — update cookie)"
	}
	if strings.HasPrefix(low, "status_401") || strings.HasPrefix(low, "status_403") {
		return "Provider Auth Rejected (HTTP 401/403 — update cookie or proxy)"
	}
	if strings.Contains(low, "timeout") || strings.Contains(low, "eof") || strings.Contains(low, "connection refused") || strings.Contains(low, "no such host") || strings.Contains(low, "dial tcp") {
		return "Network / Proxy Error (" + r + " — auto-rechecks every 5m)"
	}
	if r == "" {
		return "Provider Cookie Expired (update cookie)"
	}
	return r
}

func parsePoolCookieHeader(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if strings.HasPrefix(raw, "[") {
		var arr []struct {
			Name  string `json:"name"`
			Value string `json:"value"`
		}
		if json.Unmarshal([]byte(raw), &arr) == nil && len(arr) > 0 {
			parts := make([]string, 0, len(arr))
			for _, c := range arr {
				if strings.TrimSpace(c.Name) != "" {
					parts = append(parts, c.Name+"="+c.Value)
				}
			}
			return strings.Join(parts, "; ")
		}
	}
	if strings.HasPrefix(raw, "{") {
		var obj map[string]any
		if json.Unmarshal([]byte(raw), &obj) == nil {
			if rawCookies, ok := obj["cookies"]; ok {
				if b, err := json.Marshal(rawCookies); err == nil {
					if hdr := parsePoolCookieHeader(string(b)); hdr != "" {
						return hdr
					}
				}
			}
			if s, ok := obj["cookie"].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return raw
}

func normalizePoolProxy(raw string) *url.URL {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if !strings.Contains(s, "://") {
		parts := strings.Split(s, ":")
		if len(parts) == 4 {
			s = fmt.Sprintf("http://%s:%s@%s:%s", url.QueryEscape(parts[2]), url.QueryEscape(parts[3]), parts[0], parts[1])
		} else {
			s = "http://" + s
		}
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil
	}
	return u
}

func probeRecloudSlot(upstreamURL, cookieRaw, proxyRaw string) (healthy bool, kind string, reason string) {
	healthy, kind, reason, _ = probeRecloudSlotRefresh(upstreamURL, cookieRaw, proxyRaw)
	return healthy, kind, reason
}

// probeRecloudSlotRefresh GETs the Semrush/tool home with the stored cookie.
// On success it returns a refreshed cookie JSON (Set-Cookie merged) so callers can
// re-store a working cookie without a full portal login/capture.
func probeRecloudSlotRefresh(upstreamURL, cookieRaw, proxyRaw string) (healthy bool, kind string, reason string, refreshedCookie string) {
	upURL := normalizeUpstreamURL(upstreamURL)
	if upURL == "" {
		return false, "provider_expired", "Invalid upstream URL", ""
	}
	cookieHdr := parsePoolCookieHeader(cookieRaw)
	if cookieHdr == "" {
		return false, "provider_expired", "Missing Cookie (paste cookie to activate)", ""
	}
	targetParsed, err := url.Parse(upURL)
	if err != nil {
		return false, "provider_expired", "Invalid upstream URL", ""
	}
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true},
	}
	if pu := normalizePoolProxy(proxyRaw); pu != nil {
		tr.Proxy = http.ProxyURL(pu)
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   10 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	probePath := "/"
	hostLow := strings.ToLower(targetParsed.Host)
	upLow := strings.ToLower(upURL)
	if strings.HasPrefix(hostLow, "siteaudit") && strings.HasSuffix(hostLow, ".semrush.com.in") {
		probePath = "/siteaudit/"
	} else if strings.HasSuffix(strings.TrimRight(upLow, "/"), "/siteaudit") {
		// Upstream already ends with /siteaudit — don't append another path segment.
		probePath = "/"
	} else if strings.Contains(hostLow, "accesstool.in") && strings.Contains(upLow, "siteaudit") {
		probePath = "/siteaudit/"
	}
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(upURL, "/")+probePath, nil)
	if err != nil {
		return false, "network", "Request error: " + err.Error(), ""
	}
	req.Header.Set("Cookie", cookieHdr)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")

	resp, err := client.Do(req)
	if err != nil {
		return false, "network", humanizeRecloudError("network", err.Error()), ""
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 128*1024))
	bodyLow := strings.ToLower(string(bodyBytes))
	refreshed := mergePoolCookieRefresh(cookieRaw, resp.Cookies(), targetParsed.Host)

	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return false, "provider_expired", humanizeRecloudError("provider_expired", fmt.Sprintf("status_%d", resp.StatusCode)), ""
	}
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := strings.TrimSpace(resp.Header.Get("Location"))
		if loc != "" {
			if lu, lerr := url.Parse(loc); lerr == nil && lu.Host != "" && !strings.EqualFold(lu.Host, targetParsed.Host) {
				return false, "provider_expired", humanizeRecloudError("provider_expired", "redirect_external:"+loc), ""
			}
			locLow := strings.ToLower(loc)
			for _, bad := range []string{"/login", "/signin", "/amember", "/protect/new-rewrite", "session_expired", "auth/login"} {
				if strings.Contains(locLow, bad) {
					return false, "provider_expired", humanizeRecloudError("provider_expired", "redirect_auth:"+loc), ""
				}
			}
		}
		return true, "", "", refreshed
	}
	for _, pat := range []string{"session expired", "access again from dashboard", "/protect/new-rewrite", "amember_redirect", "please login to continue"} {
		if strings.Contains(bodyLow, pat) {
			return false, "provider_expired", humanizeRecloudError("provider_expired", "body:"+pat), ""
		}
	}
	// Recloud capacity / maintenance page — not provider logout. Cooldown + 30s silent recheck.
	if busy, busyReason := isRecloudSemrushBusyHTML(bodyBytes); busy {
		return false, "upstream_logged_out", humanizeRecloudError("upstream_logged_out", busyReason), ""
	}
	if strings.Contains(bodyLow, `setdefaults("user_type", "unlogged")`) || strings.Contains(bodyLow, `"usertype": "unlogged"`) {
		return false, "upstream_logged_out", humanizeRecloudError("upstream_logged_out", "semrush_unlogged"), ""
	}
	if idx := strings.Index(bodyLow, "<title"); idx != -1 {
		end := strings.Index(bodyLow[idx:], "</title>")
		if end != -1 {
			title := bodyLow[idx : idx+end]
			if strings.Contains(title, "log in") || strings.Contains(title, "login") || strings.Contains(title, "sign up") || strings.Contains(title, "register") {
				return false, "upstream_logged_out", humanizeRecloudError("upstream_logged_out", "semrush_guest_title"), ""
			}
		}
	}
	if resp.StatusCode >= 500 {
		if busy, busyReason := isRecloudSemrushBusyHTML(bodyBytes); busy {
			return false, "upstream_logged_out", humanizeRecloudError("upstream_logged_out", busyReason), ""
		}
		return false, "network", fmt.Sprintf("Upstream Server Error (HTTP %d — auto-rechecks every 5m)", resp.StatusCode), ""
	}
	if isMarkhorPoolUpstream(upURL) {
		if markhorPoolOneMomentHTML(bodyBytes) {
			return false, "provider_expired", humanizeRecloudError("provider_expired", "markhor_one_moment"), ""
		}
		if markhorPoolSignedOutHTML(bodyBytes) {
			return false, "provider_expired", humanizeRecloudError("provider_expired", "markhor_signed_out"), ""
		}
		if ok, rsn := probeMarkhorPoolChallenge(client, cookieHdr, upURL); !ok {
			return false, "provider_expired", humanizeRecloudError("provider_expired", rsn), ""
		}
	}
	return true, "", "", refreshed
}

func stripRecloudHTMLNoise(low string) string {
	for _, tag := range []string{"script", "style", "noscript"} {
		for {
			start := strings.Index(low, "<"+tag)
			if start < 0 {
				break
			}
			endTag := "</" + tag + ">"
			end := strings.Index(low[start:], endTag)
			if end < 0 {
				low = low[:start]
				break
			}
			low = low[:start] + " " + low[start+end+len(endTag):]
		}
	}
	return low
}

// isRecloudSemrushBusyHTML detects provider capacity / "SERVER UNDER MAINTENANCE" pages.
// These are temporary Semrush-side states → cooldown, never autofetch/down.
// Style/script are stripped so Nox CSS content:"please try with another server" on healthy
// Domain Overview pages does not false-trigger cooldown.
func isRecloudSemrushBusyHTML(body []byte) (bool, string) {
	if len(body) == 0 {
		return false, ""
	}
	low := stripRecloudHTMLNoise(strings.ToLower(string(body)))
	switch {
	case strings.Contains(low, "server under maintenance"),
		strings.Contains(low, "currently under maintenance"),
		strings.Contains(low, "switch server on dashboard"),
		strings.Contains(low, "switch to another available server"):
		return true, "semrush_busy:server_under_maintenance"
	case strings.Contains(low, "please try with another server"),
		strings.Contains(low, "try with another server"):
		return true, "semrush_busy:try_another_server"
	default:
		return false, ""
	}
}

func isMarkhorPoolUpstream(upURL string) bool {
	return strings.Contains(strings.ToLower(strings.TrimSpace(upURL)), "markhorseotool.com")
}

func markhorPoolOneMomentHTML(body []byte) bool {
	if len(body) == 0 || len(body) > 64<<10 {
		return false
	}
	low := strings.ToLower(string(body))
	return strings.Contains(low, `data-mh-bl="1"`) ||
		strings.Contains(low, "data-mh-bl='1'") ||
		strings.Contains(low, "<title>one moment</title>") ||
		strings.Contains(low, `id="mh-bl-wait"`)
}

func markhorPoolSignedOutHTML(body []byte) bool {
	if markhorPoolOneMomentHTML(body) {
		return false
	}
	if len(body) > 64<<10 {
		return false
	}
	low := strings.ToLower(string(body))
	return strings.Contains(low, "you have been signed out") ||
		strings.Contains(low, "markhor session has ended")
}

// probeMarkhorPoolChallenge GETs /__mh/b/c only (never POST /e). Confirms the portal
// session can still mint mh_bp — a live /member/ check is not enough after one-shot enroll.
func probeMarkhorPoolChallenge(client *http.Client, cookieHdr, toolOrigin string) (bool, string) {
	toolOrigin = strings.TrimRight(strings.TrimSpace(toolOrigin), "/")
	if toolOrigin == "" || strings.TrimSpace(cookieHdr) == "" || client == nil {
		return false, "markhor_challenge_missing_input"
	}
	req, err := http.NewRequest(http.MethodGet, toolOrigin+"/__mh/b/c", nil)
	if err != nil {
		return false, "markhor_challenge_request"
	}
	if u, err := url.Parse(toolOrigin); err == nil && u.Host != "" {
		req.Host = u.Host
	}
	req.Header.Set("Cookie", cookieHdr)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", toolOrigin)
	req.Header.Set("Referer", toolOrigin+"/")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return false, "markhor_challenge_network"
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	var out struct {
		C   string `json:"c"`
		Off bool   `json:"off"`
	}
	if json.Unmarshal(raw, &out) == nil && strings.TrimSpace(out.C) != "" && !out.Off {
		return true, ""
	}
	if markhorPoolChallengeSpent(raw) {
		return false, "markhor_enroll_spent"
	}
	return false, "markhor_challenge_failed"
}

func markhorPoolChallengeSpent(raw []byte) bool {
	low := strings.ToLower(string(raw))
	return strings.Contains(low, `"out":1`) ||
		strings.Contains(low, `"out": 1`) ||
		strings.Contains(low, `"error":"signed_out"`) ||
		strings.Contains(low, "signed_out")
}

// mergePoolCookieRefresh overlays Set-Cookie onto the stored pool cookie JSON (or header string).
func mergePoolCookieRefresh(cookieRaw string, setCookies []*http.Cookie, host string) string {
	raw := strings.TrimSpace(cookieRaw)
	if raw == "" {
		return ""
	}
	if len(setCookies) == 0 {
		return raw
	}
	host = strings.TrimSpace(host)
	existing := automation.ParseStoredCookies(raw)
	byName := map[string]automation.Cookie{}
	for _, c := range existing {
		name := strings.TrimSpace(c.Name)
		if name == "" {
			continue
		}
		byName[name] = c
	}
	changed := false
	for _, sc := range setCookies {
		if sc == nil || strings.TrimSpace(sc.Name) == "" || sc.Value == "" {
			continue
		}
		dom := strings.TrimSpace(sc.Domain)
		if dom == "" {
			dom = host
		}
		path := strings.TrimSpace(sc.Path)
		if path == "" {
			path = "/"
		}
		next := automation.Cookie{
			Domain:   dom,
			HostOnly: !strings.HasPrefix(dom, "."),
			HTTPOnly: sc.HttpOnly,
			Name:     sc.Name,
			Path:     path,
			Secure:   sc.Secure,
			Session:  sc.MaxAge == 0 && sc.Expires.IsZero(),
			Value:    sc.Value,
		}
		if prev, ok := byName[sc.Name]; !ok || prev.Value != sc.Value {
			changed = true
		}
		byName[sc.Name] = next
	}
	if !changed && len(existing) > 0 {
		return raw
	}
	out := make([]automation.Cookie, 0, len(byName))
	for _, c := range byName {
		out = append(out, c)
	}
	encoded, err := automation.CookiesToJSON(out)
	if err != nil || strings.TrimSpace(encoded) == "" {
		return raw
	}
	// Preserve wrapped {"userAgent","cookies"} shape when that is what was stored.
	if strings.HasPrefix(raw, "{") {
		var wrap map[string]any
		if json.Unmarshal([]byte(raw), &wrap) == nil {
			if _, ok := wrap["cookies"]; ok {
				wrap["cookies"] = json.RawMessage(encoded)
				if b, merr := json.Marshal(wrap); merr == nil {
					return string(b)
				}
			}
		}
	}
	return encoded
}

// tryKeepHealthyRecloudSlot probes the slot home cookie first.
// If it still works, re-stores the (possibly refreshed) cookie and syncs followers — no login/capture.
func (s *server) tryKeepHealthyRecloudSlot(slotID int) bool {
	if slotID <= 0 || s == nil || s.db == nil {
		return false
	}
	var upURL, cookie, proxy string
	err := s.db.QueryRow(`SELECT upstream_url, COALESCE(cookie,''), COALESCE(proxy,'') FROM recloud_pool_slots WHERE id=?`, slotID).
		Scan(&upURL, &cookie, &proxy)
	if err != nil || strings.TrimSpace(cookie) == "" {
		return false
	}
	ok, _, reason, refreshed := probeRecloudSlotRefresh(upURL, cookie, proxy)
	if !ok {
		log.Printf("[recloud-pool] slot #%d cookie-first miss: %s", slotID, reason)
		return false
	}
	if strings.TrimSpace(refreshed) == "" {
		refreshed = cookie
	}
	if !s.writeRecloudPoolCookieForSlot(slotID, refreshed) {
		return false
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`UPDATE recloud_pool_slots
		SET cookie=?, status='healthy', cooldown_until='', last_error='', last_checked_at=?
		WHERE pool_source_id=?`, refreshed, now, slotID)
	log.Printf("[recloud-pool] slot #%d cookie still healthy — updated without login", slotID)
	return true
}

// tryKeepHealthyRecloudSlotsForJob probes every source slot bound to the job.
// Returns (keptHealthy, totalSourceSlots).
func (s *server) tryKeepHealthyRecloudSlotsForJob(jobID int) (kept, total int) {
	if jobID <= 0 || s == nil || s.db == nil {
		return 0, 0
	}
	rows, err := s.db.Query(`SELECT id FROM recloud_pool_slots
		WHERE automation_job_id=?
		   OR pool_source_id IN (SELECT id FROM recloud_pool_slots WHERE automation_job_id=?)
		ORDER BY id ASC`, jobID, jobID)
	if err != nil {
		return 0, 0
	}
	var ids []int
	for rows.Next() {
		var id int
		if rows.Scan(&id) == nil && id > 0 {
			ids = append(ids, id)
		}
	}
	rows.Close()
	total = len(ids)
	for _, id := range ids {
		if s.tryKeepHealthyRecloudSlot(id) {
			kept++
		}
	}
	return kept, total
}

func (s *server) recheckRecloudSlotByID(slotID int) (string, string, error) {
	var upURL, cookie, proxy, curStatus string
	var jobID, poolSourceID int
	err := s.db.QueryRow(`SELECT upstream_url, COALESCE(cookie,''), COALESCE(proxy,''), status, automation_job_id, COALESCE(pool_source_id,0) FROM recloud_pool_slots WHERE id=?`, slotID).
		Scan(&upURL, &cookie, &proxy, &curStatus, &jobID, &poolSourceID)
	if err != nil {
		return "", "", err
	}
	if jobID <= 0 && poolSourceID > 0 {
		_ = s.db.QueryRow(`SELECT automation_job_id FROM recloud_pool_slots WHERE id=?`, poolSourceID).Scan(&jobID)
	}
	nowTime := time.Now().UTC()
	now := nowTime.Format(time.RFC3339)
	ok, kind, reason := probeRecloudSlot(upURL, cookie, proxy)
	if ok {
		_, _ = s.db.Exec(`UPDATE recloud_pool_slots SET status='healthy', cooldown_until='', last_error='', last_checked_at=? WHERE id=?`, now, slotID)
		return "healthy", "", nil
	}
	// Semrush busy / Semrush guest page — stay in cooldown; never wake automation from the 30s checker.
	if kind == "upstream_logged_out" {
		_, _ = s.db.Exec(`UPDATE recloud_pool_slots SET status='cooldown', cooldown_until='', last_error=?, last_checked_at=? WHERE id=?`, reason, now, slotID)
		return "cooldown", reason, nil
	}
	// During cooldown (or any recheck), real provider cookie death → refresh if a job is linked.
	if kind == "provider_expired" && jobID > 0 {
		s.markRecloudPoolRefreshingForTrigger(slotID, poolSourceID)
		go s.triggerRecloudSlotAutomation(jobID, slotID)
		return "refreshing", reason, nil
	}
	newStatus := "down"
	_, _ = s.db.Exec(`UPDATE recloud_pool_slots SET status=?, cooldown_until='', last_error=?, last_checked_at=? WHERE id=?`, newStatus, reason, now, slotID)
	return newStatus, reason, nil
}

func (s *server) pollRecloudPool() {
	// Wait briefly on startup, then auto-recheck down/cooldown slots every 5 minutes
	time.Sleep(15 * time.Second)
	runOnce := func() {
		// All cookies empty → no user can be assigned → failover never fires. Wake linked jobs.
		s.wakeMissingCookieAutomationJobs()
		// Only auto-probe manual slots (automation_job_id=0); on-demand automation slots refresh on real user demand!
		rows, err := s.db.Query(`SELECT id, label FROM recloud_pool_slots WHERE status='down' AND COALESCE(automation_job_id,0)=0 AND TRIM(COALESCE(cookie,'')) <> '' ORDER BY id ASC`)
		if err != nil {
			return
		}
		type item struct {
			id    int
			label string
		}
		var list []item
		for rows.Next() {
			var it item
			if rows.Scan(&it.id, &it.label) == nil {
				list = append(list, it)
			}
		}
		rows.Close()
		for _, it := range list {
			st, rsn, err := s.recheckRecloudSlotByID(it.id)
			if err == nil && st == "healthy" {
				log.Printf("[recloud-pool] auto-recovered slot #%d (%s) -> healthy", it.id, it.label)
			} else if err == nil {
				log.Printf("[recloud-pool] recheck slot #%d (%s) still %s: %s", it.id, it.label, st, rsn)
			}
		}
	}
	runOnce()
	// Silent 30-second checker for cooldown slots (very lightweight HTTP probe; recovers immediately when provider Semrush is back)
	go func() {
		cdTicker := time.NewTicker(30 * time.Second)
		defer cdTicker.Stop()
		for range cdTicker.C {
			rows, err := s.db.Query(`SELECT id, label FROM recloud_pool_slots WHERE status='cooldown' AND TRIM(COALESCE(cookie,'')) <> '' ORDER BY id ASC`)
			if err != nil {
				continue
			}
			type item struct {
				id    int
				label string
			}
			var list []item
			for rows.Next() {
				var it item
				if rows.Scan(&it.id, &it.label) == nil {
					list = append(list, it)
				}
			}
			rows.Close()
			for _, it := range list {
				st, rsn, err := s.recheckRecloudSlotByID(it.id)
				if err != nil {
					continue
				}
				switch st {
				case "healthy":
					log.Printf("[recloud-pool] silent cooldown check recovered slot #%d (%s) -> healthy", it.id, it.label)
				case "refreshing":
					log.Printf("[recloud-pool] silent cooldown check slot #%d (%s) provider expired -> automation: %s", it.id, it.label, rsn)
				case "cooldown":
					// still Semrush-side busy/guest — leave in cooldown
				default:
					log.Printf("[recloud-pool] silent cooldown check slot #%d (%s) still %s: %s", it.id, it.label, st, rsn)
				}
			}
		}
	}()
	ticker := time.NewTicker(5 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		runOnce()
	}
}

func (s *server) checkRecloudPoolSlots(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	var body struct {
		SlotID    int `json:"slot_id"`
		WebsiteID int `json:"website_id"`
	}
	_ = readBody(r, &body)
	if body.SlotID > 0 {
		var wid int
		if err := s.db.QueryRow(`SELECT website_id FROM recloud_pool_slots WHERE id=?`, body.SlotID).Scan(&wid); err != nil {
			writeErr(w, 404, "slot not found")
			return
		}
		if !s.canAccessPoolWebsite(op, wid) {
			writeErr(w, 403, "forbidden")
			return
		}
		st, rsn, err := s.recheckRecloudSlotByID(body.SlotID)
		if err != nil {
			writeErr(w, 500, err.Error())
			return
		}
		writeJSON(w, 200, map[string]any{"ok": true, "slot_id": body.SlotID, "status": st, "last_error": rsn})
		return
	}
	where, args := s.scope(op, "website_id")
	if body.WebsiteID > 0 {
		where += " AND website_id = ?"
		args = append(args, body.WebsiteID)
	}
	rows, err := s.db.Query(`SELECT id FROM recloud_pool_slots WHERE `+where+` AND TRIM(COALESCE(cookie,'')) <> '' ORDER BY id ASC`, args...)
	if err != nil {
		writeErr(w, 500, err.Error())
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
	recovered := 0
	for _, id := range ids {
		if st, _, err := s.recheckRecloudSlotByID(id); err == nil && st == "healthy" {
			recovered++
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "checked": len(ids), "healthy": recovered})
}

func (s *server) writeRecloudPoolCookiesForJob(jobID int, rawCookie string) int {
	if jobID <= 0 || strings.TrimSpace(rawCookie) == "" {
		return 0
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`UPDATE recloud_pool_slots
		SET cookie=?, status='healthy', cooldown_until='', last_error='', last_checked_at=?
		WHERE automation_job_id=?
		   OR pool_source_id IN (SELECT id FROM recloud_pool_slots WHERE automation_job_id=?)`,
		strings.TrimSpace(rawCookie), now, jobID, jobID)
	if err != nil {
		return 0
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		log.Printf("[recloud-pool] automation job #%d updated %d pool slot(s) -> healthy", jobID, n)
	}
	return int(n)
}

func (s *server) writeRecloudPoolCookieForSlot(slotID int, rawCookie string) bool {
	if slotID <= 0 || strings.TrimSpace(rawCookie) == "" {
		return false
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := s.db.Exec(`UPDATE recloud_pool_slots
		SET cookie=?, status='healthy', cooldown_until='', last_error='', last_checked_at=?
		WHERE id=?`, strings.TrimSpace(rawCookie), now, slotID)
	if err != nil {
		return false
	}
	n, _ := res.RowsAffected()
	return n > 0
}

func (s *server) markRecloudPoolSlotDown(slotID int, reason string) {
	if slotID <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`UPDATE recloud_pool_slots
		SET status='down', cooldown_until='', last_error=?, last_checked_at=?
		WHERE id=?`, strings.TrimSpace(reason), now, slotID)
}

// markRecloudPoolSlotCooldown is for temporary Semrush-side busy/maintenance.
// The 30s silent probe recovers the slot when the page returns to normal — never wakes autofetch.
func (s *server) markRecloudPoolSlotCooldown(slotID int, reason string) {
	if slotID <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`UPDATE recloud_pool_slots
		SET status='cooldown', cooldown_until='', last_error=?, last_checked_at=?
		WHERE id=?`, strings.TrimSpace(reason), now, slotID)
}

func (s *server) markRecloudPoolSlotsFailedForJob(job automationJobRow, err error, reason string) {
	now := time.Now().UTC().Format(time.RFC3339)
	if errors.Is(err, automation.ErrRejected) || strings.Contains(strings.ToLower(reason), "authentication problem") || strings.Contains(strings.ToLower(reason), "rejected") {
		msg := "Account Blocked (Authentication problem / invalid login — update credentials or re-enable)"
		_, _ = s.db.Exec(`UPDATE recloud_pool_slots
			SET status='down', cooldown_until='', last_error=?, last_checked_at=?
			WHERE automation_job_id=? OR automation_job_id IN (SELECT id FROM automation_jobs WHERE credential_id=?)`,
			msg, now, job.ID, job.CredentialID)
		return
	}
	msg := "Automation failed: " + strings.TrimSpace(reason)
	_, _ = s.db.Exec(`UPDATE recloud_pool_slots
		SET status='down', cooldown_until='', last_error=?, last_checked_at=?
		WHERE automation_job_id=?`, msg, now, job.ID)
}

// markRecloudPoolRefreshingForTrigger marks the failing slot and its whole cookie-share
// group (source + pooled followers) as refreshing so logout on any follower wakes the same job.
func (s *server) markRecloudPoolRefreshingForTrigger(slotID, poolSourceID int) {
	if slotID <= 0 {
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	msg := "Refreshing cookie on-demand via linked automation job..."
	src := poolSourceID
	if src <= 0 {
		src = slotID
	}
	_, _ = s.db.Exec(`UPDATE recloud_pool_slots
		SET status='refreshing', cooldown_until='', last_error=?, last_checked_at=?
		WHERE id=? OR pool_source_id=? OR id=?`, msg, now, src, src, slotID)
}

func (s *server) triggerRecloudSlotAutomation(jobID, slotID int) {
	s.triggerRecloudSlotAutomationWithCause(jobID, slotID, "failover")
}

func (s *server) triggerRecloudSlotAutomationWithCause(jobID, slotID int, cause string) {
	if jobID <= 0 {
		return
	}
	recloudAutoMu.Lock()
	if recloudAutoInFlight[jobID] {
		recloudAutoMu.Unlock()
		return
	}
	recloudAutoInFlight[jobID] = true
	recloudAutoMu.Unlock()
	defer func() {
		recloudAutoMu.Lock()
		delete(recloudAutoInFlight, jobID)
		recloudAutoMu.Unlock()
	}()

	// Markhor mh_bp enroll is one-shot per login. A portal session can still look
	// "valid" on /member/ after enroll is spent — wipe storage AND slot cookies so
	// cookie-first keep cannot resurrect the spent PHPSESSID; job must Capture fresh.
	var provider string
	var credID int
	_ = s.db.QueryRow(`SELECT provider, credential_id FROM automation_jobs WHERE id=?`, jobID).Scan(&provider, &credID)
	if strings.EqualFold(strings.TrimSpace(provider), "markhor") && credID > 0 {
		if _, err := s.db.Exec(`DELETE FROM automation_storage WHERE credential_id=?`, credID); err == nil {
			log.Printf("[recloud-pool] markhor job #%d: cleared stored session so failover re-logins", jobID)
		}
		nowClear := time.Now().UTC().Format(time.RFC3339)
		if res, err := s.db.Exec(`UPDATE recloud_pool_slots
			SET cookie='', status='refreshing', cooldown_until='', last_error=?, last_checked_at=?
			WHERE automation_job_id=?
			   OR pool_source_id IN (SELECT id FROM recloud_pool_slots WHERE automation_job_id=?)`,
			"Markhor session spent — waiting for fresh login cookie", nowClear, jobID, jobID); err == nil {
			if n, _ := res.RowsAffected(); n > 0 {
				log.Printf("[recloud-pool] markhor job #%d: cleared %d slot cookie(s) before re-login", jobID, n)
			}
		}
	}

	cause = strings.TrimSpace(cause)
	if cause == "" {
		cause = "failover"
	}
	// Keep under historical VARCHAR(16) until MODIFY widen applies on MySQL.
	if len(cause) > 16 {
		cause = cause[:16]
	}
	log.Printf("[recloud-pool] triggering on-demand automation job #%d for slot #%d cause=%s", jobID, slotID, cause)
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`UPDATE automation_jobs SET running=0, run_cause='', run_requested=1, queued_cause=?, updated_at=? WHERE id=? AND enabled=1`, cause, now, jobID)
	ctx, cancel := context.WithTimeout(context.Background(), automationJobTimeout)
	defer cancel()
	s.runAutomationJob(ctx, jobID)
}

func (s *server) resolveRecloudSlotAutomationJobID(slotID int) (jobID, poolSourceID int, label string, ok bool) {
	if slotID <= 0 || s == nil || s.db == nil {
		return 0, 0, "", false
	}
	err := s.db.QueryRow(`SELECT label, automation_job_id, COALESCE(pool_source_id,0) FROM recloud_pool_slots WHERE id=?`, slotID).
		Scan(&label, &jobID, &poolSourceID)
	if err != nil {
		return 0, 0, "", false
	}
	if jobID <= 0 && poolSourceID > 0 {
		_ = s.db.QueryRow(`SELECT automation_job_id FROM recloud_pool_slots WHERE id=?`, poolSourceID).Scan(&jobID)
	}
	return jobID, poolSourceID, label, jobID > 0
}

// wakeMissingCookieAutomationJobs queues linked automation when cookies are empty.
// Covers the all-down / never-assigned case where failover never fires because no user can be routed.
func (s *server) wakeMissingCookieAutomationJobs() {
	if s == nil || s.db == nil {
		return
	}
	rows, err := s.db.Query(`SELECT id, automation_job_id, COALESCE(pool_source_id,0), COALESCE(label,'')
		FROM recloud_pool_slots
		WHERE TRIM(COALESCE(cookie,'')) = ''
		  AND (COALESCE(automation_job_id,0) > 0 OR COALESCE(pool_source_id,0) > 0)
		ORDER BY id ASC`)
	if err != nil {
		return
	}
	defer rows.Close()
	seen := map[int]bool{}
	type wakeItem struct {
		slotID int
		jobID  int
		srcID  int
		label  string
	}
	var list []wakeItem
	for rows.Next() {
		var slotID, jobID, srcID int
		var label string
		if rows.Scan(&slotID, &jobID, &srcID, &label) != nil {
			continue
		}
		if jobID <= 0 && srcID > 0 {
			_ = s.db.QueryRow(`SELECT automation_job_id FROM recloud_pool_slots WHERE id=?`, srcID).Scan(&jobID)
		}
		if jobID <= 0 || seen[jobID] {
			continue
		}
		seen[jobID] = true
		list = append(list, wakeItem{slotID: slotID, jobID: jobID, srcID: srcID, label: label})
	}
	for _, it := range list {
		var lastTrigger string
		_ = s.db.QueryRow(`SELECT last_trigger_at FROM automation_jobs WHERE id=? AND enabled=1`, it.jobID).Scan(&lastTrigger)
		if automationTriggerCooling(lastTrigger, time.Now().UTC()) {
			continue
		}
		s.markRecloudPoolRefreshingForTrigger(it.slotID, it.srcID)
		log.Printf("[recloud-pool] missing-cookie wake job #%d for slot #%d (%s)", it.jobID, it.slotID, it.label)
		go s.triggerRecloudSlotAutomationWithCause(it.jobID, it.slotID, "missing")
	}
}

func (s *server) runRecloudPoolSlotAutomation(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.ensureAutomationTables()
	slotID, _ := strconv.Atoi(r.PathValue("id"))
	var websiteID int
	_ = s.db.QueryRow(`SELECT website_id FROM recloud_pool_slots WHERE id=?`, slotID).Scan(&websiteID)
	if websiteID <= 0 || !s.canAccessPoolWebsite(op, websiteID) {
		writeErr(w, 403, "You cannot manage this server")
		return
	}
	jobID, srcID, label, ok := s.resolveRecloudSlotAutomationJobID(slotID)
	if !ok {
		writeErr(w, 400, "No automation job linked to this server (or its pool source)")
		return
	}
	s.markRecloudPoolRefreshingForTrigger(slotID, srcID)
	go s.triggerRecloudSlotAutomationWithCause(jobID, slotID, "manual")
	writeJSON(w, 200, map[string]any{"ok": true, "slot_id": slotID, "job_id": jobID, "label": label})
}

func (s *server) runRecloudPoolAllAutomation(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.ensureAutomationTables()
	var body struct {
		WebsiteID   int  `json:"website_id"`
		MissingOnly bool `json:"missing_only"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if body.WebsiteID > 0 && !s.canAccessPoolWebsite(op, body.WebsiteID) {
		writeErr(w, 403, "You cannot manage this website")
		return
	}
	where, args := s.scope(op, "website_id")
	if body.WebsiteID > 0 {
		where += ` AND website_id=?`
		args = append(args, body.WebsiteID)
	}
	q := `SELECT id, automation_job_id, COALESCE(pool_source_id,0), COALESCE(label,''), TRIM(COALESCE(cookie,''))
		FROM recloud_pool_slots WHERE ` + where + ` ORDER BY id ASC`
	rows, err := s.db.Query(q, args...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	defer rows.Close()
	seen := map[int]bool{}
	type started struct {
		SlotID int    `json:"slot_id"`
		JobID  int    `json:"job_id"`
		Label  string `json:"label"`
	}
	var out []started
	for rows.Next() {
		var slotID, jobID, srcID int
		var label, cookie string
		if rows.Scan(&slotID, &jobID, &srcID, &label, &cookie) != nil {
			continue
		}
		if body.MissingOnly && strings.TrimSpace(cookie) != "" {
			continue
		}
		if jobID <= 0 && srcID > 0 {
			_ = s.db.QueryRow(`SELECT automation_job_id FROM recloud_pool_slots WHERE id=?`, srcID).Scan(&jobID)
		}
		if jobID <= 0 || seen[jobID] {
			continue
		}
		seen[jobID] = true
		s.markRecloudPoolRefreshingForTrigger(slotID, srcID)
		go s.triggerRecloudSlotAutomationWithCause(jobID, slotID, "manual")
		out = append(out, started{SlotID: slotID, JobID: jobID, Label: label})
	}
	writeJSON(w, 200, map[string]any{"ok": true, "started": len(out), "jobs": out})
}
