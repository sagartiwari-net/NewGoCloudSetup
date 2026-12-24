package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

const semrushHourlyProbeURL = "https://www.semrush.com/analytics/keywordoverview/?q=semrush&db=us"

func isSemrushHourlyLimitText(body string) bool {
	low := strings.ToLower(body)
	return strings.Contains(low, "reached your report limit for this hour") ||
		strings.Contains(low, "report limit for this hour")
}

func isSemrushGuestHTML(body string) bool {
	return strings.Contains(body, `href="/login/?src=header`) ||
		strings.Contains(body, `id="snav-header-log-in-button"`) ||
		strings.Contains(body, "Don't have a Semrush account?") ||
		strings.Contains(body, "Don&#39;t have a Semrush account?") ||
		(strings.Contains(body, "Sign in with Google") && strings.Contains(body, "Forgot your password?"))
}

func probeSemrushHourlyCookie(cookieRaw, proxyRaw string) (recovered bool, stillLimited bool, reason string) {
	cookieHdr := normalizeCookieInput(cookieRaw)
	if strings.TrimSpace(cookieHdr) == "" {
		return false, false, "missing_cookie"
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	if pu := normalizePoolProxy(proxyRaw); pu != nil {
		tr.Proxy = http.ProxyURL(pu)
	}
	client := &http.Client{
		Transport: tr,
		Timeout:   12 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	req, err := http.NewRequest(http.MethodGet, semrushHourlyProbeURL, nil)
	if err != nil {
		return false, false, "bad_request"
	}
	req.Header.Set("Cookie", cookieHdr)
	req.Header.Set("Accept", "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8")
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/149.0.0.0 Safari/537.36")
	resp, err := client.Do(req)
	if err != nil {
		return false, false, "network:" + err.Error()
	}
	defer resp.Body.Close()
	bodyBytes, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	body := string(bodyBytes)
	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := strings.ToLower(resp.Header.Get("Location"))
		if strings.Contains(loc, "/login") || strings.Contains(loc, "/signup") || strings.Contains(loc, "/sso/") {
			return false, false, "redirect_login"
		}
	}
	if isSemrushHourlyLimitText(body) {
		return false, true, "hourly_limit"
	}
	if isSemrushGuestHTML(body) {
		return false, false, "logged_out"
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return false, false, fmt.Sprintf("status_%d", resp.StatusCode)
	}
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		return true, false, ""
	}
	return false, false, fmt.Sprintf("status_%d", resp.StatusCode)
}

// pollSemrushHourlyCooldown silently rechecks Semrush accounts/slots in cooldown
// (hourly report limit) every 30s and restores them when Semrush allows reports again.
func (s *server) pollSemrushHourlyCooldown() {
	time.Sleep(12 * time.Second)
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	log.Printf("[semrush-hourly] silent cooldown recovery started (every 30s)")
	for range ticker.C {
		s.recoverMappedHourlyCooldown()
		s.recoverOfficialSlotHourlyCooldown()
		s.recoverAccountPoolHourlyCooldown()
	}
}

func (s *server) recoverMappedHourlyCooldown() {
	rows, err := s.db.Query(`SELECT a.id, a.name, COALESCE(a.cookie,''),
		COALESCE(NULLIF(a.proxy,''), COALESCE(p.endpoint,''))
		FROM accounts a
		LEFT JOIN proxies p ON p.id = a.proxy_id
		WHERE LOWER(a.status)='cooldown' AND LENGTH(TRIM(COALESCE(a.cookie,'')))>10
		ORDER BY a.id ASC LIMIT 40`)
	if err != nil {
		return
	}
	type item struct {
		id              int
		name, cookie, proxy string
	}
	var list []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.name, &it.cookie, &it.proxy) == nil {
			list = append(list, it)
		}
	}
	rows.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, it := range list {
		ok, still, reason := probeSemrushHourlyCookie(it.cookie, it.proxy)
		if ok {
			_, _ = s.db.Exec(`UPDATE accounts SET status='active', failure_count=0, last_used_at=?, description=CASE WHEN description LIKE 'Cooldown:%' THEN '' ELSE description END WHERE id=?`,
				now, it.id)
			log.Printf("[semrush-hourly] mapped account #%d (%s) recovered -> active", it.id, it.name)
			continue
		}
		if still {
			continue
		}
		if reason == "logged_out" || reason == "redirect_login" || strings.HasPrefix(reason, "status_") {
			_, _ = s.db.Exec(`UPDATE accounts SET status='logged_out', last_used_at=? WHERE id=?`, now, it.id)
			log.Printf("[semrush-hourly] mapped account #%d (%s) cooldown → logged_out (%s)", it.id, it.name, reason)
			var wid int
			_ = s.db.QueryRow(`SELECT website_id FROM accounts WHERE id=?`, it.id).Scan(&wid)
			s.recordMappedSemrushLogout(wid, it.id, "", "cooldown_probe:"+reason, "", "")
		}
	}
}

func (s *server) recoverOfficialSlotHourlyCooldown() {
	rows, err := s.db.Query(`SELECT id, label, COALESCE(cookie,''), COALESCE(proxy,'')
		FROM semrush_official_slots
		WHERE status='cooldown' AND LENGTH(TRIM(COALESCE(cookie,'')))>10
		ORDER BY id ASC LIMIT 40`)
	if err != nil {
		return
	}
	type item struct {
		id            int
		label, cookie, proxy string
	}
	var list []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.label, &it.cookie, &it.proxy) == nil {
			list = append(list, it)
		}
	}
	rows.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	for _, it := range list {
		ok, still, reason := probeSemrushHourlyCookie(it.cookie, it.proxy)
		if ok {
			_, _ = s.db.Exec(`UPDATE semrush_official_slots SET status='healthy', last_error='', last_checked_at=? WHERE id=?`, now, it.id)
			log.Printf("[semrush-hourly] official slot #%d (%s) recovered -> healthy", it.id, it.label)
			continue
		}
		if still {
			_, _ = s.db.Exec(`UPDATE semrush_official_slots SET last_checked_at=? WHERE id=?`, now, it.id)
			continue
		}
		if reason == "logged_out" || reason == "redirect_login" {
			_, _ = s.db.Exec(`UPDATE semrush_official_slots SET status='down', last_error=?, last_checked_at=? WHERE id=?`,
				"Cookie expired during hourly cooldown", now, it.id)
			log.Printf("[semrush-hourly] official slot #%d (%s) cooldown → down (%s)", it.id, it.label, reason)
		}
	}
}

func (s *server) recoverAccountPoolHourlyCooldown() {
	rows, err := s.db.Query(`SELECT id, email, COALESCE(cookie,''), COALESCE(proxy,'')
		FROM account_pool
		WHERE LOWER(tool_name)='semrush' AND status='cooldown' AND LENGTH(TRIM(COALESCE(cookie,'')))>10
		ORDER BY id ASC LIMIT 40`)
	if err != nil {
		return
	}
	type item struct {
		id            int
		email, cookie, proxy string
	}
	var list []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.email, &it.cookie, &it.proxy) == nil {
			list = append(list, it)
		}
	}
	rows.Close()
	now := time.Now().UTC().Format(time.RFC3339)
	// Nothing else would put a waiting account to work when the website has no
	// active one.
	wake := func(wid int) {
		var active int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM account_pool WHERE website_id=? AND LOWER(tool_name)='semrush' AND status='active' AND LENGTH(COALESCE(cookie,''))>0`, wid).Scan(&active)
		if wid > 0 && active == 0 {
			resetPoolRetry(wid)
			go s.retryAccountPool(wid)
		}
	}
	for _, it := range list {
		var wid int
		_ = s.db.QueryRow(`SELECT website_id FROM account_pool WHERE id=?`, it.id).Scan(&wid)
		ok, still, reason := probeSemrushHourlyCookie(it.cookie, it.proxy)
		if ok {
			_, _ = s.db.Exec(`UPDATE account_pool SET status='standby', last_error='', cooldown_until='', failed_at='' WHERE id=?`, it.id)
			log.Printf("[semrush-hourly] account_pool #%d (%s) recovered -> standby", it.id, it.email)
			wake(wid)
			continue
		}
		if still {
			continue
		}
		if reason == "logged_out" || reason == "redirect_login" {
			// The session ended while it waited: log in again with the password.
			_, _ = s.db.Exec(`UPDATE account_pool SET status='standby', cookie='', cookie_updated_at='', last_error=?, cooldown_until='', failed_at=? WHERE id=?`,
				"Session ended during the hourly limit, waiting for a new login", now, it.id)
			log.Printf("[semrush-hourly] account_pool #%d (%s) cooldown → standby without cookie (%s)", it.id, it.email, reason)
			s.recordPoolSemrushLogout(wid, it.id, "(none)", "cooldown_probe:"+reason, "", "")
			wake(wid)
		}
	}
}
