package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"panel-api/automation"
	"panel-api/automation/rankytools"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

var (
	rankySyncMu      sync.Mutex
	rankySyncRunning = map[int]bool{}
	rankySyncLast    = map[int]time.Time{}

	smoLogsMu sync.Mutex
	smoLogs   = []smoLogEntry{}
)

type smoLogEntry struct {
	Time      string `json:"time"`
	WebsiteID int    `json:"website_id"`
	Level     string `json:"level"`
	Message   string `json:"message"`
}

func appendSMOLog(websiteID int, level, msg string) {
	smoLogsMu.Lock()
	defer smoLogsMu.Unlock()
	smoLogs = append([]smoLogEntry{{
		Time:      time.Now().UTC().Format(time.RFC3339),
		WebsiteID: websiteID,
		Level:     level,
		Message:   msg,
	}}, smoLogs...)
	if len(smoLogs) > 40 {
		smoLogs = smoLogs[:40]
	}
}

func getSMOLogs(websiteID int) []smoLogEntry {
	smoLogsMu.Lock()
	defer smoLogsMu.Unlock()
	out := make([]smoLogEntry, 0, len(smoLogs))
	for _, e := range smoLogs {
		if websiteID <= 0 || e.WebsiteID == websiteID {
			out = append(out, e)
		}
	}
	return out
}

func ensureSemrushOfficialPoolTable(db *sql.DB, isMySQL bool) {
	if isMySQL {
		_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS semrush_official_slots (
			id INT PRIMARY KEY AUTO_INCREMENT,
			website_id INT NOT NULL DEFAULT 0,
			source_type VARCHAR(32) NOT NULL DEFAULT 'manual',
			label VARCHAR(120) NOT NULL DEFAULT '',
			semrush_uid VARCHAR(64) NOT NULL DEFAULT '',
			ranky_lb_id INT NOT NULL DEFAULT 0,
			cookie MEDIUMTEXT NOT NULL,
			proxy VARCHAR(255) NOT NULL DEFAULT '',
			pool_source_id INT NOT NULL DEFAULT 0,
			status VARCHAR(32) NOT NULL DEFAULT 'healthy',
			last_error TEXT NOT NULL,
			active_users INT NOT NULL DEFAULT 0,
			last_checked_at VARCHAR(64) NOT NULL DEFAULT '',
			created_at VARCHAR(64) NOT NULL DEFAULT '',
			show_limit TINYINT(1) NOT NULL DEFAULT 0,
			INDEX idx_smo_site_status (website_id, status),
			INDEX idx_smo_source_uid (website_id, source_type, semrush_uid)
		) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`)
		_, _ = db.Exec(`ALTER TABLE semrush_official_slots ADD COLUMN show_limit TINYINT(1) NOT NULL DEFAULT 0`)
		return
	}
	_, _ = db.Exec(`CREATE TABLE IF NOT EXISTS semrush_official_slots (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		website_id INTEGER NOT NULL DEFAULT 0,
		source_type TEXT NOT NULL DEFAULT 'manual',
		label TEXT NOT NULL DEFAULT '',
		semrush_uid TEXT NOT NULL DEFAULT '',
		ranky_lb_id INTEGER NOT NULL DEFAULT 0,
		cookie TEXT NOT NULL DEFAULT '',
		proxy TEXT NOT NULL DEFAULT '',
		pool_source_id INTEGER NOT NULL DEFAULT 0,
		status TEXT NOT NULL DEFAULT 'healthy',
		last_error TEXT NOT NULL DEFAULT '',
		active_users INTEGER NOT NULL DEFAULT 0,
		last_checked_at TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL DEFAULT ''
	)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_smo_site_status ON semrush_official_slots(website_id, status)`)
	_, _ = db.Exec(`CREATE INDEX IF NOT EXISTS idx_smo_source_uid ON semrush_official_slots(website_id, source_type, semrush_uid)`)
	_, _ = db.Exec(`ALTER TABLE semrush_official_slots ADD COLUMN show_limit INTEGER NOT NULL DEFAULT 0`)
}

func decodeJWTUid(jwtToken string) string {
	parts := strings.Split(strings.TrimSpace(jwtToken), ".")
	if len(parts) < 2 {
		return ""
	}
	payload := parts[1]
	if m := len(payload) % 4; m != 0 {
		payload += strings.Repeat("=", 4-m)
	}
	b, err := base64.URLEncoding.DecodeString(payload)
	if err != nil {
		return ""
	}
	var obj map[string]any
	if json.Unmarshal(b, &obj) != nil {
		return ""
	}
	if v, ok := obj["uid"]; ok {
		switch n := v.(type) {
		case float64:
			return fmt.Sprintf("%.0f", n)
		default:
			return fmt.Sprintf("%v", v)
		}
	}
	return ""
}

// normalizeCookieInput accepts Cookie-Editor JSON array, J2TEAM/GoAuto JSON object
// ({"url":"...","cookies":[...]} or {"cookie":"..."}), double-encoded JSON, Netscape format,
// or a raw "k=v; k2=v2" header string, and always returns a sanitized single-line Cookie header.
func normalizeCookieInput(raw string) string {
	s := strings.TrimSpace(strings.TrimPrefix(raw, "\ufeff"))
	if s == "" {
		return ""
	}
	cleanVal := func(v string) string {
		r := strings.NewReplacer("\r", "", "\n", "", "\x00", "", "\t", " ")
		return strings.TrimSpace(r.Replace(v))
	}
	// Handle double-encoded JSON string: "\"[...]\""
	if len(s) >= 2 && s[0] == '"' && s[len(s)-1] == '"' {
		var unquoted string
		if json.Unmarshal([]byte(s), &unquoted) == nil && strings.TrimSpace(unquoted) != "" {
			return normalizeCookieInput(unquoted)
		}
	}
	extractFromArray := func(items []map[string]any) string {
		if len(items) == 0 {
			return ""
		}
		type entry struct {
			name   string
			val    string
			prio   int
			order  int
		}
		byName := make(map[string]entry, len(items))
		order := 0
		for _, item := range items {
			name := ""
			if v, ok := item["name"]; ok {
				name = cleanVal(fmt.Sprint(v))
			} else if v, ok := item["Name"]; ok {
				name = cleanVal(fmt.Sprint(v))
			}
			if name == "" {
				continue
			}
			val := ""
			if v, ok := item["value"]; ok && v != nil {
				val = cleanVal(fmt.Sprint(v))
			} else if v, ok := item["Value"]; ok && v != nil {
				val = cleanVal(fmt.Sprint(v))
			}
			domain := ""
			if v, ok := item["domain"]; ok && v != nil {
				domain = strings.ToLower(cleanVal(fmt.Sprint(v)))
			} else if v, ok := item["Domain"]; ok && v != nil {
				domain = strings.ToLower(cleanVal(fmt.Sprint(v)))
			}
			// Skip unrelated third-party domains when domain metadata is present
			if domain != "" && !strings.Contains(domain, "semrush.com") {
				continue
			}
			prio := 1
			if domain == "www.semrush.com" || domain == ".semrush.com" || domain == "semrush.com" {
				prio = 3
			} else if domain == "" {
				prio = 2
			}
			if prev, exists := byName[name]; !exists || prio >= prev.prio {
				idx := order
				if exists {
					idx = prev.order
				} else {
					order++
				}
				byName[name] = entry{name: name, val: val, prio: prio, order: idx}
			}
		}
		if len(byName) == 0 {
			return ""
		}
		ordered := make([]entry, 0, len(byName))
		for _, e := range byName {
			ordered = append(ordered, e)
		}
		sort.Slice(ordered, func(i, j int) bool { return ordered[i].order < ordered[j].order })
		parts := make([]string, 0, len(ordered))
		for _, e := range ordered {
			parts = append(parts, e.name+"="+e.val)
		}
		return strings.Join(parts, "; ")
	}
	if strings.HasPrefix(s, "[") {
		var items []map[string]any
		if json.Unmarshal([]byte(s), &items) == nil && len(items) > 0 {
			if out := extractFromArray(items); out != "" {
				return out
			}
		}
	}
	if strings.HasPrefix(s, "{") {
		var obj map[string]any
		if json.Unmarshal([]byte(s), &obj) == nil && len(obj) > 0 {
			for _, key := range []string{"cookies", "Cookies", "data"} {
				if rawArr, ok := obj[key]; ok {
					if b, err := json.Marshal(rawArr); err == nil {
						var items []map[string]any
						if json.Unmarshal(b, &items) == nil && len(items) > 0 {
							if out := extractFromArray(items); out != "" {
								return out
							}
						}
					}
				}
			}
			if rawStr, ok := obj["cookie"].(string); ok && strings.TrimSpace(rawStr) != "" {
				return normalizeCookieInput(rawStr)
			}
		}
	}
	// Strip optional leading "Cookie:" header label
	if len(s) > 7 && strings.EqualFold(s[:7], "cookie:") {
		s = strings.TrimSpace(s[7:])
	}
	return cleanVal(s)
}

func (s *server) getAutoLoginSlotLimit(websiteID int) int {
	if websiteID <= 0 {
		return 1
	}
	key := fmt.Sprintf("smo_auto_slots_%d", websiteID)
	var val string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE "key"=?`, key).Scan(&val); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(val)); err == nil && n >= 0 && n <= 10 {
			return n
		}
	}
	return 1
}

func (s *server) getSemrushOfficialConfig(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	wid, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("website_id")))
	if wid <= 0 {
		writeErr(w, 400, "website_id required")
		return
	}
	if op.Role != "master" && !s.owns(op, wid) {
		writeErr(w, 403, "website not allowed")
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":               true,
		"website_id":       wid,
		"auto_login_slots": s.getAutoLoginSlotLimit(wid),
	})
}

func (s *server) saveSemrushOfficialConfig(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	var body struct {
		WebsiteID      int `json:"website_id"`
		AutoLoginSlots int `json:"auto_login_slots"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.WebsiteID <= 0 {
		writeErr(w, 400, "website_id required")
		return
	}
	if op.Role != "master" && !s.owns(op, body.WebsiteID) {
		writeErr(w, 403, "website not allowed")
		return
	}
	if body.AutoLoginSlots < 0 {
		body.AutoLoginSlots = 0
	}
	if body.AutoLoginSlots > 5 {
		body.AutoLoginSlots = 5
	}
	key := fmt.Sprintf("smo_auto_slots_%d", body.WebsiteID)
	val := strconv.Itoa(body.AutoLoginSlots)
	var exists int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM settings WHERE "key"=?`, key).Scan(&exists)
	if exists > 0 {
		_, _ = s.db.Exec(`UPDATE settings SET value=? WHERE "key"=?`, val, key)
	} else {
		_, _ = s.db.Exec(`INSERT INTO settings ("key", value) VALUES (?,?)`, key, val)
	}
	if body.AutoLoginSlots > 0 {
		go s.autoWakeAccountPool(body.WebsiteID)
	}
	writeJSON(w, 200, map[string]any{"ok": true, "website_id": body.WebsiteID, "auto_login_slots": body.AutoLoginSlots})
}

func (s *server) getRankyPortalCookieHeader(ctx context.Context) (string, error) {
	s.ensureAutomationTables()
	var credID int
	var username, passEnc string
	err := s.db.QueryRow(`SELECT id, username, password_enc FROM automation_credentials WHERE LOWER(provider)='rankytools' ORDER BY id ASC LIMIT 1`).
		Scan(&credID, &username, &passEnc)
	if err != nil {
		return "", fmt.Errorf("no rankytools credential configured in Automation Credentials")
	}
	recipe := rankytools.Recipe{}
	stored := s.readAutomationCookies(credID)
	if len(stored) > 0 {
		if valid, updated, cerr := recipe.Check(ctx, stored); cerr == nil && valid {
			if len(updated) > 0 {
				_ = s.saveAutomationCookies(credID, updated)
				stored = updated
			}
			return joinAutomationCookies(stored), nil
		}
	}
	pass, err := decryptAutomation(passEnc)
	if err != nil || strings.TrimSpace(pass) == "" {
		return "", fmt.Errorf("rankytools password could not be decrypted")
	}
	fresh, err := recipe.Login(ctx, username, pass)
	if err != nil {
		return "", fmt.Errorf("rankytools login failed: %v", err)
	}
	_ = s.saveAutomationCookies(credID, fresh)
	return joinAutomationCookies(fresh), nil
}

func joinAutomationCookies(cookies []automation.Cookie) string {
	parts := make([]string, 0, len(cookies))
	for _, c := range cookies {
		if strings.TrimSpace(c.Name) != "" {
			parts = append(parts, strings.TrimSpace(c.Name)+"="+c.Value)
		}
	}
	return strings.Join(parts, "; ")
}

// syncRankyToolsOfficialPool dynamically discovers live LBs from sr.rankytools.com/_rt-lb-list,
// streams working Semrush PHPSESSID + SSO-JWT cookies into semrush_official_slots (source_type='rankytools'),
// updates existing UIDs in-place, and removes dead/offline rankytools slots.
// NEVER touches manual or account_pool slots.
func (s *server) syncRankyToolsOfficialPool(websiteID int, force bool) (added int, updated int, removed int, err error) {
	if websiteID <= 0 {
		return 0, 0, 0, fmt.Errorf("website_id required")
	}
	rankySyncMu.Lock()
	if rankySyncRunning[websiteID] {
		rankySyncMu.Unlock()
		return 0, 0, 0, nil
	}
	if !force && time.Since(rankySyncLast[websiteID]) < 2*time.Minute {
		rankySyncMu.Unlock()
		return 0, 0, 0, nil
	}
	rankySyncRunning[websiteID] = true
	rankySyncMu.Unlock()
	defer func() {
		rankySyncMu.Lock()
		delete(rankySyncRunning, websiteID)
		rankySyncLast[websiteID] = time.Now()
		rankySyncMu.Unlock()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	portalCookie, err := s.getRankyPortalCookieHeader(ctx)
	if err != nil {
		log.Printf("[semrush-official] ranky sync website=%d portal error: %v", websiteID, err)
		appendSMOLog(websiteID, "error", fmt.Sprintf("RankyTools auth error: %v", err))
		return 0, 0, 0, err
	}

	client := &http.Client{
		Timeout: 15 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
		Transport: &http.Transport{
			MaxIdleConns:        10,
			MaxIdleConnsPerHost: 10,
			IdleConnTimeout:     60 * time.Second,
		},
	}
	ua := "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"

	listReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://sr.rankytools.com/_rt-lb-list", nil)
	listReq.Header.Set("Cookie", portalCookie)
	listReq.Header.Set("User-Agent", ua)
	listResp, err := client.Do(listReq)
	if err != nil {
		return 0, 0, 0, err
	}
	listBody, _ := io.ReadAll(io.LimitReader(listResp.Body, 256*1024))
	listResp.Body.Close()

	var lbData struct {
		OK  bool `json:"ok"`
		LBs []struct {
			ID   int    `json:"id"`
			Name string `json:"name"`
		} `json:"lbs"`
	}
	if err := json.Unmarshal(listBody, &lbData); err != nil || !lbData.OK || len(lbData.LBs) == 0 {
		appendSMOLog(websiteID, "error", "RankyTools _rt-lb-list failed or returned 0 LBs")
		return 0, 0, 0, fmt.Errorf("failed to read live LB list from rankytools")
	}

	liveUIDs := map[string]bool{}
	now := time.Now().UTC().Format(time.RFC3339)
	skippedNoCookie := 0
	skippedGuest := 0

	for _, lb := range lbData.LBs {
		swPayload, _ := json.Marshal(map[string]int{"lbId": lb.ID})
		swReq, _ := http.NewRequestWithContext(ctx, http.MethodPost, "https://sr.rankytools.com/_rt-lb-switch", bytes.NewReader(swPayload))
		swReq.Header.Set("Cookie", portalCookie)
		swReq.Header.Set("Content-Type", "application/json")
		swReq.Header.Set("User-Agent", ua)
		swResp, serr := client.Do(swReq)
		if serr != nil {
			continue
		}
		swBody, _ := io.ReadAll(io.LimitReader(swResp.Body, 32*1024))
		swCookies := swResp.Cookies()
		swResp.Body.Close()
		var swRes struct {
			OK bool `json:"ok"`
		}
		if json.Unmarshal(swBody, &swRes) != nil || !swRes.OK {
			continue
		}

		// Merge any cookies set by _rt-lb-switch (e.g. LB routing cookie) into the request Cookie header
		lbCookieHdr := portalCookie
		for _, c := range swCookies {
			if c != nil && strings.TrimSpace(c.Name) != "" && strings.TrimSpace(c.Value) != "" {
				lbCookieHdr += "; " + c.Name + "=" + c.Value
			}
		}

		var phpSess, ssoJWT string
		collectCookies := func(cookies []*http.Cookie) {
			for _, c := range cookies {
				if c.Name == "PHPSESSID" && strings.TrimSpace(c.Value) != "" {
					phpSess = c.Value
				} else if c.Name == "SSO-JWT" && strings.TrimSpace(c.Value) != "" {
					ssoJWT = c.Value
				}
			}
		}
		collectCookies(swCookies)
		lbClient := &http.Client{
			Timeout:   15 * time.Second,
			Transport: client.Transport,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if req.Response != nil {
					collectCookies(req.Response.Cookies())
				}
				if len(via) >= 5 {
					return http.ErrUseLastResponse
				}
				req.Header.Set("Cookie", lbCookieHdr)
				req.Header.Set("User-Agent", ua)
				return nil
			},
		}
		for _, probePath := range []string{"/analytics/overview/", "/home/"} {
			if phpSess != "" && ssoJWT != "" && decodeJWTUid(ssoJWT) != "" {
				break
			}
			ovReq, _ := http.NewRequestWithContext(ctx, http.MethodGet, "https://sr.rankytools.com"+probePath, nil)
			ovReq.Header.Set("Cookie", lbCookieHdr)
			ovReq.Header.Set("User-Agent", ua)
			ovResp, oerr := lbClient.Do(ovReq)
			if oerr != nil {
				continue
			}
			_, _ = io.Copy(io.Discard, io.LimitReader(ovResp.Body, 64*1024))
			ovResp.Body.Close()
			collectCookies(ovResp.Cookies())
		}
		if phpSess == "" || ssoJWT == "" {
			skippedNoCookie++
			log.Printf("[semrush-official] ranky lb=%d (%s) skipped: missing PHPSESSID/SSO-JWT", lb.ID, lb.Name)
			continue
		}
		uid := decodeJWTUid(ssoJWT)
		if uid == "" {
			skippedGuest++
			log.Printf("[semrush-official] ranky lb=%d (%s) skipped: guest/logged-out SSO-JWT (no numeric uid)", lb.ID, lb.Name)
			continue
		}
		if liveUIDs[uid] {
			continue // Deduplicate identical Semrush account across LBs
		}
		liveUIDs[uid] = true

		cookieStr := fmt.Sprintf("PHPSESSID=%s; SSO-JWT=%s", phpSess, ssoJWT)
		label := strings.TrimSpace(lb.Name)
		if label == "" {
			label = fmt.Sprintf("LB %d", lb.ID)
		}

		var existingID int
		err := s.db.QueryRow(`SELECT id FROM semrush_official_slots WHERE website_id=? AND source_type='rankytools' AND semrush_uid=? LIMIT 1`, websiteID, uid).Scan(&existingID)
		if err == nil && existingID > 0 {
			_, _ = s.db.Exec(`UPDATE semrush_official_slots SET label=?, ranky_lb_id=?, cookie=?, status='healthy', last_error='', last_checked_at=? WHERE id=?`,
				label, lb.ID, cookieStr, now, existingID)
			updated++
		} else {
			if _, ierr := s.db.Exec(`INSERT INTO semrush_official_slots (website_id, source_type, label, semrush_uid, ranky_lb_id, cookie, proxy, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
				VALUES (?,'rankytools',?,?,?,?,'',0,'healthy','',0,?,?)`,
				websiteID, label, uid, lb.ID, cookieStr, now, now); ierr != nil {
				log.Printf("[semrush-official] insert ranky slot err: %v", ierr)
			} else {
				added++
			}
		}
	}

	// Remove dead/offline rankytools slots that are no longer working (never touches manual/account_pool!)
	// Safety guard: if a transient RankyTools glitch returned 0 live UIDs, NEVER wipe existing working slots.
	if len(liveUIDs) > 0 {
		rows, err := s.db.Query(`SELECT id, semrush_uid FROM semrush_official_slots WHERE website_id=? AND source_type='rankytools'`, websiteID)
		if err == nil {
			var toDelete []int
			for rows.Next() {
				var id int
				var uid string
				if rows.Scan(&id, &uid) == nil && !liveUIDs[uid] {
					toDelete = append(toDelete, id)
				}
			}
			rows.Close()
			for _, id := range toDelete {
				_, _ = s.db.Exec(`DELETE FROM semrush_official_slots WHERE id=?`, id)
				removed++
			}
		}
	}

	log.Printf("[semrush-official] ranky sync website=%d done: total_lbs=%d live=%d added=%d updated=%d removed=%d no_cookie=%d guest=%d",
		websiteID, len(lbData.LBs), len(liveUIDs), added, updated, removed, skippedNoCookie, skippedGuest)
	lvl := "info"
	if len(liveUIDs) == 0 {
		lvl = "warn"
	}
	appendSMOLog(websiteID, lvl, fmt.Sprintf("RankyTools sync: %d LBs scanned -> %d live (+%d added, %d updated, -%d removed, %d no-cookie, %d guest)",
		len(lbData.LBs), len(liveUIDs), added, updated, removed, skippedNoCookie, skippedGuest))
	return added, updated, removed, nil
}

func (s *server) listSemrushOfficialPool(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	isMaster := op.Role == "master"
	where, args := s.scope(op, "sp.website_id")
	if widStr := strings.TrimSpace(r.URL.Query().Get("website_id")); widStr != "" && widStr != "all" {
		if wid, err := strconv.Atoi(widStr); err == nil && wid > 0 {
			where += " AND sp.website_id = ?"
			args = append(args, wid)
		}
	}
	if !isMaster {
		where += " AND sp.source_type <> 'rankytools'"
	}
	rows, err := s.db.Query(`SELECT sp.id, sp.website_id, COALESCE(w.name,''), COALESCE(w.domain,''),
		sp.source_type, sp.label, sp.semrush_uid, sp.ranky_lb_id, LENGTH(COALESCE(sp.cookie,'')),
		sp.proxy, COALESCE(sp.pool_source_id,0), COALESCE(src.label,''),
		(SELECT COUNT(*) FROM semrush_official_slots c WHERE c.pool_source_id = sp.id),
		sp.status, sp.last_error, sp.active_users, sp.last_checked_at, sp.created_at, COALESCE(sp.show_limit,0)
		FROM semrush_official_slots sp
		LEFT JOIN websites w ON w.id = sp.website_id
		LEFT JOIN semrush_official_slots src ON src.id = sp.pool_source_id
		WHERE `+where+` ORDER BY sp.website_id ASC, CASE sp.source_type WHEN 'manual' THEN 1 ELSE 2 END, sp.id ASC`, args...)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	items := []map[string]any{}
	for rows.Next() {
		var id, wid, lbID, cookieLen, poolSourceID, pooledCount, activeUsers, showLim int
		var wName, wDomain, sourceType, label, uid, proxy, poolSourceLabel, status, lastErr, lastChecked, createdAt string
		if rows.Scan(&id, &wid, &wName, &wDomain, &sourceType, &label, &uid, &lbID, &cookieLen, &proxy, &poolSourceID, &poolSourceLabel, &pooledCount, &status, &lastErr, &activeUsers, &lastChecked, &createdAt, &showLim) == nil {
			item := map[string]any{
				"id":              id,
				"website_id":      wid,
				"website_name":    wName,
				"website_domain":  wDomain,
				"source_type":     sourceType,
				"label":           label,
				"semrush_uid":     uid,
				"ranky_lb_id":     lbID,
				"has_cookie":      cookieLen > 10,
				"cookie_len":      cookieLen,
				"proxy":           proxy,
				"status":          status,
				"last_error":      lastErr,
				"active_users":    activeUsers,
				"last_checked_at": lastChecked,
				"created_at":      createdAt,
				"show_limit":      showLim == 1,
			}
			if isMaster {
				item["pool_source_id"] = poolSourceID
				item["pool_source_label"] = poolSourceLabel
				item["pooled_count"] = pooledCount
			}
			items = append(items, item)
		}
	}
	rows.Close()

	// Also project Mapped Accounts (accounts table) so manual cookies + proxies + reseller scoping work natively!
	maWhere, maArgs := s.scope(op, "a.website_id")
	if widStr := strings.TrimSpace(r.URL.Query().Get("website_id")); widStr != "" && widStr != "all" {
		if wid, err := strconv.Atoi(widStr); err == nil && wid > 0 {
			maWhere += " AND a.website_id = ?"
			maArgs = append(maArgs, wid)
		}
	}
	maRows, _ := s.db.Query(`SELECT a.id, a.website_id, COALESCE(w.name,''), COALESCE(w.domain,''),
		a.name, COALESCE(a.cookie,''), COALESCE(NULLIF(a.proxy,''), COALESCE(p.endpoint,'')), a.status, COALESCE(a.cookie_updated_at,'')
		FROM accounts a
		LEFT JOIN websites w ON w.id = a.website_id
		LEFT JOIN proxies p ON p.id = a.proxy_id
		WHERE `+maWhere+` AND (
			a.website_id IN (SELECT DISTINCT website_id FROM semrush_official_slots)
			OR a.website_id IN (SELECT DISTINCT website_id FROM account_pool WHERE LOWER(tool_name)='semrush')
			OR LOWER(COALESCE(w.domain,'')) LIKE '%smrspro%'
		) AND COALESCE(a.description,'') NOT LIKE 'Active: %'
		ORDER BY a.website_id ASC, a.id ASC`, maArgs...)
	if maRows != nil {
		var mapped []map[string]any
		for maRows.Next() {
			var aid, wid int
			var wName, wDomain, name, rawCookie, proxy, st, updatedAt string
			if maRows.Scan(&aid, &wid, &wName, &wDomain, &name, &rawCookie, &proxy, &st, &updatedAt) == nil {
				norm := normalizeCookieInput(rawCookie)
				slotStatus := "down"
				if strings.EqualFold(st, "active") && len(norm) > 10 {
					slotStatus = "healthy"
				}
				mapped = append(mapped, map[string]any{
					"id":              1000000 + aid,
					"account_id":      aid,
					"website_id":      wid,
					"website_name":    wName,
					"website_domain":  wDomain,
					"source_type":     "mapped_account",
					"label":           name,
					"semrush_uid":     "",
					"has_cookie":      len(norm) > 10,
					"cookie_len":      len(norm),
					"proxy":           proxy,
					"status":          slotStatus,
					"last_error":      "",
					"active_users":    0,
					"last_checked_at": updatedAt,
				})
			}
		}
		maRows.Close()
		items = append(mapped, items...)
	}

	// Also project Reserved Auto-Login slots (account_pool active Semrush accounts) for visible websites
	apWhere, apArgs := s.scope(op, "ap.website_id")
	if widStr := strings.TrimSpace(r.URL.Query().Get("website_id")); widStr != "" && widStr != "all" {
		if wid, err := strconv.Atoi(widStr); err == nil && wid > 0 {
			apWhere += " AND ap.website_id = ?"
			apArgs = append(apArgs, wid)
		}
	}
	apRows, _ := s.db.Query(`SELECT ap.id, ap.website_id, COALESCE(w.name,''), COALESCE(w.domain,''), ap.email, LENGTH(COALESCE(ap.cookie,'')), ap.status, ap.last_error, ap.cookie_updated_at
		FROM account_pool ap LEFT JOIN websites w ON w.id = ap.website_id
		WHERE `+apWhere+` AND LOWER(ap.tool_name)='semrush' AND ap.status='active' AND LENGTH(COALESCE(ap.cookie,''))>0 ORDER BY ap.id ASC`, apArgs...)
	if apRows != nil {
		type apRow struct {
			apID, wid, cookieLen                                    int
			wName, wDomain, email, st, lastErr, updatedAt string
		}
		var apList []apRow
		for apRows.Next() {
			var r apRow
			if apRows.Scan(&r.apID, &r.wid, &r.wName, &r.wDomain, &r.email, &r.cookieLen, &r.st, &r.lastErr, &r.updatedAt) == nil {
				apList = append(apList, r)
			}
		}
		apRows.Close()
		var reserved []map[string]any
		for _, r := range apList {
			slotStatus := "healthy"
			slotErr := r.lastErr
			if s.isAutoPoolMirrorInactive(r.wid) {
				slotStatus = "inactive"
				slotErr = "Marked inactive in Mapped Accounts"
			} else if s.getAutoLoginSlotLimit(r.wid) <= 0 {
				slotStatus = "inactive"
				slotErr = "Auto-Login slots set to 0 in Website settings"
			}
			reserved = append(reserved, map[string]any{
				"id":              -r.apID,
				"website_id":      r.wid,
				"website_name":    r.wName,
				"website_domain":  r.wDomain,
				"source_type":     "account_pool",
				"label":           "Auto-Login (" + r.email + ")",
				"semrush_uid":     "",
				"has_cookie":      r.cookieLen > 10,
				"cookie_len":      r.cookieLen,
				"proxy":           "", // used directly; its proxy is only for logging in
				"status":          slotStatus,
				"last_error":      slotErr,
				"active_users":    0,
				"last_checked_at": r.updatedAt,
			})
		}
		items = append(reserved, items...)
	}

	wWhere, wArgs := s.scope(op, "id")
	wRows, _ := s.db.Query(`SELECT id, name, domain FROM websites WHERE `+wWhere+` AND (
		id IN (SELECT DISTINCT website_id FROM semrush_official_slots)
		OR id IN (SELECT DISTINCT website_id FROM account_pool WHERE LOWER(tool_name)='semrush')
		OR LOWER(domain) LIKE '%smrspro%'
	) ORDER BY name ASC`, wArgs...)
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

	autoLoginSlots := 1
	if widStr := strings.TrimSpace(r.URL.Query().Get("website_id")); widStr != "" && widStr != "all" {
		if wid, err := strconv.Atoi(widStr); err == nil && wid > 0 {
			autoLoginSlots = s.getAutoLoginSlotLimit(wid)
		}
	} else if len(websites) > 0 {
		if wid, ok := websites[0]["id"].(int); ok && wid > 0 {
			autoLoginSlots = s.getAutoLoginSlotLimit(wid)
		}
	}

	filterWid := 0
	if widStr := strings.TrimSpace(r.URL.Query().Get("website_id")); widStr != "" && widStr != "all" {
		if wid, err := strconv.Atoi(widStr); err == nil && wid > 0 {
			filterWid = wid
		}
	}
	writeJSON(w, 200, map[string]any{
		"items":            items,
		"websites":         websites,
		"is_master":        isMaster,
		"auto_login_slots": autoLoginSlots,
		"logs":             getSMOLogs(filterWid),
	})
}

func (s *server) saveSemrushOfficialSlot(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	isMaster := op.Role == "master"
	var body struct {
		ID           int    `json:"id"`
		WebsiteID    int    `json:"website_id"`
		Label        string `json:"label"`
		Cookie       string `json:"cookie"`
		Proxy        string `json:"proxy"`
		PoolSourceID int    `json:"pool_source_id"`
		Status       string `json:"status"`
	}
	if err := readBody(r, &body); err != nil {
		writeErr(w, 400, "invalid json")
		return
	}
	if body.WebsiteID <= 0 || !s.canAccessPoolWebsite(op, body.WebsiteID) {
		writeErr(w, 403, "invalid or forbidden website_id")
		return
	}
	label := strings.TrimSpace(body.Label)
	if label == "" {
		label = "Manual Server"
	}
	status := strings.TrimSpace(body.Status)
	if status == "" {
		status = "healthy"
	}
	poolSourceID := 0
	if isMaster {
		poolSourceID = body.PoolSourceID
		if poolSourceID == body.ID {
			poolSourceID = 0
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	cookieToSave := strings.TrimSpace(body.Cookie)
	if cookieToSave == "" && poolSourceID > 0 {
		_ = s.db.QueryRow(`SELECT COALESCE(cookie,'') FROM semrush_official_slots WHERE id=? AND website_id=?`, poolSourceID, body.WebsiteID).Scan(&cookieToSave)
	}
	if body.ID > 0 {
		if cookieToSave != "" {
			_, err := s.db.Exec(`UPDATE semrush_official_slots SET label=?, cookie=?, proxy=?, pool_source_id=?, status='healthy', last_error='', last_checked_at=? WHERE id=? AND website_id=?`,
				label, cookieToSave, strings.TrimSpace(body.Proxy), poolSourceID, now, body.ID, body.WebsiteID)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
			_, _ = s.db.Exec(`UPDATE semrush_official_slots SET cookie=?, status='healthy', last_error='', last_checked_at=? WHERE website_id=? AND pool_source_id=?`,
				cookieToSave, now, body.WebsiteID, body.ID)
		} else {
			_, err := s.db.Exec(`UPDATE semrush_official_slots SET label=?, proxy=?, pool_source_id=?, status=?, last_error=CASE WHEN ?='healthy' THEN '' ELSE last_error END, last_checked_at=? WHERE id=? AND website_id=?`,
				label, strings.TrimSpace(body.Proxy), poolSourceID, status, status, now, body.ID, body.WebsiteID)
			if err != nil {
				writeErr(w, 500, err.Error())
				return
			}
		}
		writeJSON(w, 200, map[string]any{"ok": true, "id": body.ID})
		return
	}
	res, err := s.db.Exec(`INSERT INTO semrush_official_slots (website_id, source_type, label, semrush_uid, ranky_lb_id, cookie, proxy, pool_source_id, status, last_error, active_users, last_checked_at, created_at)
		VALUES (?,'manual',?,'',0,?,?,?,?, '', 0, ?, ?)`,
		body.WebsiteID, label, cookieToSave, strings.TrimSpace(body.Proxy), poolSourceID, status, now, now)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	id64, _ := res.LastInsertId()
	writeJSON(w, 200, map[string]any{"ok": true, "id": id64})
}

func (s *server) deleteSemrushOfficialSlot(w http.ResponseWriter, r *http.Request) {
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
	var sourceType string
	if err := s.db.QueryRow(`SELECT website_id, source_type FROM semrush_official_slots WHERE id=?`, id).Scan(&wid, &sourceType); err != nil {
		writeErr(w, 404, "not found")
		return
	}
	if !s.canAccessPoolWebsite(op, wid) || (sourceType == "rankytools" && op.Role != "master") {
		writeErr(w, 403, "forbidden")
		return
	}
	var pooled int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM semrush_official_slots WHERE pool_source_id=?`, id).Scan(&pooled)
	if pooled > 0 {
		writeErr(w, 400, fmt.Sprintf("Cannot delete: %d server(s) share cookies from this server. Unlink them first.", pooled))
		return
	}
	_, _ = s.db.Exec(`DELETE FROM semrush_official_slots WHERE id=?`, id)
	writeJSON(w, 200, map[string]any{"ok": true})
}

func (s *server) getSemrushOfficialSlotCookie(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	if id == 0 {
		writeErr(w, 400, "invalid id")
		return
	}
	var cookie string
	if id < 0 {
		if err := s.db.QueryRow(`SELECT COALESCE(cookie,'') FROM account_pool WHERE id=?`, -id).Scan(&cookie); err != nil {
			writeErr(w, 404, "not found")
			return
		}
	} else if id >= 1000000 {
		if err := s.db.QueryRow(`SELECT COALESCE(cookie,'') FROM accounts WHERE id=?`, id-1000000).Scan(&cookie); err != nil {
			writeErr(w, 404, "not found")
			return
		}
	} else {
		if err := s.db.QueryRow(`SELECT COALESCE(cookie,'') FROM semrush_official_slots WHERE id=?`, id).Scan(&cookie); err != nil {
			writeErr(w, 404, "not found")
			return
		}
	}
	writeJSON(w, 200, map[string]any{"ok": true, "cookie": cookie})
}

func (s *server) syncRankyToolsOfficialEndpoint(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	var body struct {
		WebsiteID int `json:"website_id"`
	}
	_ = readBody(r, &body)
	if body.WebsiteID <= 0 {
		writeErr(w, 400, "website_id required")
		return
	}
	added, updated, removed, err := s.syncRankyToolsOfficialPool(body.WebsiteID, true)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok":      true,
		"added":   added,
		"updated": updated,
		"removed": removed,
	})
}

func (s *server) toggleSemrushOfficialShowLimit(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.master(w, r); !ok {
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	if id <= 0 {
		writeErr(w, 400, "invalid slot id")
		return
	}
	var body struct {
		ShowLimit bool `json:"show_limit"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "invalid body")
		return
	}
	v := 0
	if body.ShowLimit {
		v = 1
	}
	if _, err := s.db.Exec(`UPDATE semrush_official_slots SET show_limit=? WHERE id=?`, v, id); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "id": id, "show_limit": body.ShowLimit})
}

func (s *server) isAutoPoolMirrorInactive(websiteID int) bool {
	var st string
	err := s.db.QueryRow(`SELECT COALESCE(status,'active') FROM accounts WHERE website_id=? AND description LIKE 'Active:%' ORDER BY id ASC LIMIT 1`, websiteID).Scan(&st)
	if err != nil {
		return false
	}
	return strings.ToLower(strings.TrimSpace(st)) != "active"
}

// internalSemrushOfficialSlots returns ALL healthy slots for a website across all 3 isolated sources
// (1. account_pool active slot, 2. manual slots, 3. rankytools slots) for least-busy load balancing.
func (s *server) internalSemrushOfficialSlots(w http.ResponseWriter, r *http.Request) {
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
	slots := []map[string]any{}

	// 1. Reserved Auto-Login slots from account_pool (up to configurable max_auto_login_slots)
	apShowLim := true
	var apAccShow int
	if err := s.db.QueryRow(`SELECT COALESCE(show_limit,1) FROM accounts WHERE website_id=? ORDER BY id ASC LIMIT 1`, wid).Scan(&apAccShow); err == nil {
		apShowLim = apAccShow == 1
	}
	autoLimit := s.getAutoLoginSlotLimit(wid)
	if autoLimit > 0 && !s.isAutoPoolMirrorInactive(wid) {
		apRows, err := s.db.Query(`SELECT id, email, cookie FROM account_pool
			WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='active' AND LENGTH(COALESCE(cookie,''))>10
			ORDER BY id ASC LIMIT ?`, wid, autoLimit)
		if err == nil {
			for apRows.Next() {
				var apID int
				var apEmail, apCookie string
				if apRows.Scan(&apID, &apEmail, &apCookie) == nil {
					slots = append(slots, map[string]any{
						"id":           -apID,
						"source_type":  "account_pool",
						"label":        fmt.Sprintf("Server %d", len(slots)+1),
						"cookie":       normalizeCookieInput(apCookie),
						"proxy":        "", // the account's proxy is only for logging in
						"show_limit":   apShowLim,
						"active_users": 0,
					})
				}
			}
			apRows.Close()
		}
	}

	// 2. Mapped Accounts (accounts table — supports JSON cookies & reseller proxies natively!)
	maRows, err := s.db.Query(`SELECT a.id, a.name, COALESCE(a.cookie,''), COALESCE(NULLIF(a.proxy,''), COALESCE(p.endpoint,'')), COALESCE(a.show_limit,1)
		FROM accounts a LEFT JOIN proxies p ON p.id = a.proxy_id
		WHERE a.website_id=? AND LOWER(a.status)='active' AND LENGTH(COALESCE(a.cookie,''))>10 AND COALESCE(a.description,'') NOT LIKE 'Active: %'
		ORDER BY a.id ASC`, wid)
	if err == nil {
		for maRows.Next() {
			var aid, showLim int
			var name, rawCookie, proxy string
			if maRows.Scan(&aid, &name, &rawCookie, &proxy, &showLim) == nil {
				norm := normalizeCookieInput(rawCookie)
				if len(norm) > 10 {
					slots = append(slots, map[string]any{
						"id":           1000000 + aid,
						"source_type":  "mapped_account",
						"label":        fmt.Sprintf("Server %d", len(slots)+1),
						"raw_label":    name,
						"cookie":       norm,
						"proxy":        proxy,
						"show_limit":   showLim == 1,
						"active_users": 0,
					})
				}
			}
		}
		maRows.Close()
	}

	// 3. Healthy manual + rankytools slots from semrush_official_slots
	rows, err := s.db.Query(`SELECT id, source_type, label, cookie, proxy, active_users, COALESCE(show_limit,0)
		FROM semrush_official_slots
		WHERE website_id=? AND status='healthy' AND LENGTH(COALESCE(cookie,''))>10
		ORDER BY active_users ASC, id ASC`, wid)
	if err == nil {
		seq := len(slots) + 1
		for rows.Next() {
			var id, activeUsers, showLim int
			var sourceType, label, cookie, proxy string
			if rows.Scan(&id, &sourceType, &label, &cookie, &proxy, &activeUsers, &showLim) == nil {
				slots = append(slots, map[string]any{
					"id":           id,
					"source_type":  sourceType,
					"label":        fmt.Sprintf("Server %d", seq),
					"raw_label":    label,
					"cookie":       normalizeCookieInput(cookie),
					"proxy":        proxy,
					"show_limit":   showLim == 1,
					"active_users": activeUsers,
				})
				seq++
			}
		}
		rows.Close()
	}

	writeJSON(w, 200, map[string]any{"ok": true, "website_id": wid, "slots": slots})
}

// isSemrushSoftFailoverReason: transient proxy/upstream issues — rotate request only,
// never mark mapped/pool cookies logged_out/disabled (avoids false logout on network blips).
func isSemrushSoftFailoverReason(reason string) bool {
	r := strings.ToLower(strings.TrimSpace(reason))
	return strings.HasPrefix(r, "network_error") ||
		strings.HasPrefix(r, "multilogin_")
}

func (s *server) internalSemrushOfficialFailover(w http.ResponseWriter, r *http.Request) {
	var body struct {
		WebsiteID  int    `json:"website_id"`
		SlotID     int    `json:"slot_id"`
		SourceType string `json:"source_type"`
		Reason     string `json:"reason"`
		Username   string `json:"username"`
		ClientIP   string `json:"client_ip"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.WebsiteID <= 0 {
		writeErr(w, 400, "website_id required")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	reason := strings.TrimSpace(body.Reason)
	hourly := strings.Contains(strings.ToLower(reason), "hourly_report_limit")
	soft := isSemrushSoftFailoverReason(reason)
	appendSMOLog(body.WebsiteID, "warn", fmt.Sprintf("Failover slot=%d (%s): %s", body.SlotID, body.SourceType, reason))

	// Strictly isolated failover by source_type!
	// Soft reasons (network blip / multilogin wall): rotate request to another slot but do NOT kill cookies.
	switch {
	case body.SourceType == "account_pool" || body.SlotID < 0:
		apID := -body.SlotID
		if apID > 0 && !soft {
			markStatus := poolLoggedOut
			if hourly {
				markStatus = "cooldown"
			}
			go func(wid, failedID int, st, why string) {
				_, _, _ = s.activateNextSemrushPool(wid, failedID, st, "proxy_failover:"+why)
			}(body.WebsiteID, apID, markStatus, reason)
		}
	case body.SourceType == "mapped_account" || (body.SlotID >= 1000000 && body.SlotID < 2000000):
		aid := body.SlotID - 1000000
		if aid > 0 && !soft {
			if hourly {
				_, _ = s.db.Exec(`UPDATE accounts SET status='cooldown', description=?, failure_count=failure_count+1 WHERE id=?`,
					"Cooldown: hourly report limit", aid)
			} else {
				_, _ = s.db.Exec(`UPDATE accounts SET status='logged_out', failure_count=failure_count+1 WHERE id=?`, aid)
				go s.recordMappedSemrushLogout(body.WebsiteID, aid, "", reason, body.Username, body.ClientIP)
			}
		}
	case body.SourceType == "rankytools":
		if body.SlotID > 0 {
			if hourly {
				_, _ = s.db.Exec(`UPDATE semrush_official_slots SET status='cooldown', last_error=?, last_checked_at=? WHERE id=?`,
					"Hourly report limit — silent auto-check every 30s", now, body.SlotID)
			} else if !soft {
				_, _ = s.db.Exec(`UPDATE semrush_official_slots SET status='down', last_error=?, last_checked_at=? WHERE id=?`,
					"Logged out — triggering RankyTools dynamic sync", now, body.SlotID)
				go func(wid int) {
					_, _, _, _ = s.syncRankyToolsOfficialPool(wid, false)
				}(body.WebsiteID)
			}
		} else if !hourly && !soft {
			go func(wid int) {
				_, _, _, _ = s.syncRankyToolsOfficialPool(wid, false)
			}(body.WebsiteID)
		}
	default:
		// manual / mapped-style official slot
		if body.SlotID > 0 {
			if hourly {
				_, _ = s.db.Exec(`UPDATE semrush_official_slots SET status='cooldown', last_error=?, last_checked_at=? WHERE id=?`,
					"Hourly report limit — silent auto-check every 30s", now, body.SlotID)
			} else if !soft {
				_, _ = s.db.Exec(`UPDATE semrush_official_slots SET status='down', last_error=?, last_checked_at=? WHERE id=?`,
					"Cookie Expired ("+reason+")", now, body.SlotID)
			}
		}
	}

	// Return next healthy slot immediately (<50ms)
	var nextID int
	var nextSource, nextLabel, nextCookie, nextProxy string
	if body.SourceType != "account_pool" {
		var apID int
		var apCookie string
		if err := s.db.QueryRow(`SELECT id, cookie FROM account_pool
			WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='active' AND LENGTH(COALESCE(cookie,''))>10
			ORDER BY id ASC LIMIT 1`, body.WebsiteID).Scan(&apID, &apCookie); err == nil {
			writeJSON(w, 200, map[string]any{
				"ok": true,
				"slot": map[string]any{
					"id":          -apID,
					"source_type": "account_pool",
					"label":       "Server 1",
					"cookie":      apCookie,
					"proxy":       "",
				},
			})
			return
		}
	}
	err := s.db.QueryRow(`SELECT id, source_type, label, cookie, proxy FROM semrush_official_slots
		WHERE website_id=? AND id<>? AND status='healthy' AND LENGTH(COALESCE(cookie,''))>10
		ORDER BY active_users ASC, id ASC LIMIT 1`, body.WebsiteID, body.SlotID).
		Scan(&nextID, &nextSource, &nextLabel, &nextCookie, &nextProxy)
	if err != nil {
		writeJSON(w, 503, map[string]any{"ok": false, "error": "no healthy semrush slots left"})
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true,
		"slot": map[string]any{
			"id":          nextID,
			"source_type": nextSource,
			"label":       nextLabel,
			"cookie":      nextCookie,
			"proxy":       nextProxy,
		},
	})
}

// pollSemrushOfficialRanky periodically refreshes RankyTools dynamic LBs every 10 minutes
// for websites that already use RankyTools in semrush_official_slots.
func (s *server) pollSemrushOfficialRanky() {
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for range ticker.C {
		rows, err := s.db.Query(`SELECT DISTINCT website_id FROM semrush_official_slots WHERE source_type='rankytools' AND website_id > 0`)
		if err != nil {
			continue
		}
		var wids []int
		for rows.Next() {
			var wid int
			if rows.Scan(&wid) == nil && wid > 0 {
				wids = append(wids, wid)
			}
		}
		rows.Close()
		for _, wid := range wids {
			added, updated, removed, serr := s.syncRankyToolsOfficialPool(wid, false)
			if serr != nil {
				log.Printf("[semrush-official] auto-sync website=%d err: %v", wid, serr)
			} else if added > 0 || removed > 0 {
				log.Printf("[semrush-official] auto-sync website=%d: +%d added, %d updated, -%d removed", wid, added, updated, removed)
			}
		}
	}
}
