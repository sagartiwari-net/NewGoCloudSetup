package main

import (
	"crypto/tls"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	semrushHourlyLimitMarker = "reached your report limit for this hour"
	semrushHourlyProbeURL    = "https://www.semrush.com/analytics/keywordoverview/?q=semrush&db=us"
)

// detectHourlyReportLimit is Semrush's per-account hourly report cap
// ("You've reached your report limit for this hour").
func detectHourlyReportLimit(body string) bool {
	if body == "" {
		return false
	}
	low := strings.ToLower(body)
	if strings.Contains(low, semrushHourlyLimitMarker) {
		return true
	}
	// Unicode apostrophe variants Semrush sometimes emits
	return strings.Contains(body, "You’ve reached your report limit for this hour") ||
		strings.Contains(body, "You've reached your report limit for this hour") ||
		strings.Contains(body, "report limit for this hour")
}

func detectHourlyReportLimitBytes(body []byte) bool {
	if len(body) == 0 {
		return false
	}
	sample := body
	if len(sample) > 256*1024 {
		sample = sample[:256*1024]
	}
	return detectHourlyReportLimit(string(sample))
}

func normalizeProxyURL(raw string) *url.URL {
	s := strings.TrimSpace(raw)
	if s == "" {
		return nil
	}
	if !strings.Contains(s, "://") {
		s = "http://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return nil
	}
	return u
}

// probeSemrushHourlyLimit GETs a light Keyword Overview page with the account cookie.
// ok=true means logged-in and the hourly limit banner is gone.
func probeSemrushHourlyLimit(cookieHdr, proxyRaw string) (ok bool, stillLimited bool, reason string) {
	cookieHdr = strings.TrimSpace(cookieHdr)
	if cookieHdr == "" {
		return false, false, "missing_cookie"
	}
	tr := &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}
	if pu := normalizeProxyURL(proxyRaw); pu != nil {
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
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	bodyStr := string(body)

	if resp.StatusCode >= 300 && resp.StatusCode < 400 {
		loc := strings.ToLower(resp.Header.Get("Location"))
		if strings.Contains(loc, "/login") || strings.Contains(loc, "/signup") || strings.Contains(loc, "/sso/") {
			return false, false, "redirect_login"
		}
	}
	if detectHourlyReportLimit(bodyStr) {
		return false, true, "hourly_limit"
	}
	if semrushLoggedOutHTML(bodyStr) {
		return false, false, "logged_out"
	}
	if resp.StatusCode == 401 || resp.StatusCode == 403 {
		return false, false, fmt.Sprintf("status_%d", resp.StatusCode)
	}
	// Treat 200 HTML without limit/login wall as recovered.
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		return true, false, ""
	}
	return false, false, fmt.Sprintf("status_%d", resp.StatusCode)
}

// startSemrushHourlyCooldownRecovery silently rechecks Mapped Accounts marked cooldown
// (hourly report limit) every 30s and restores them to active when Semrush allows reports again.
func startSemrushHourlyCooldownRecovery() {
	go func() {
		time.Sleep(8 * time.Second)
		ticker := time.NewTicker(30 * time.Second)
		defer ticker.Stop()
		for {
			recoverSemrushHourlyCooldownAccounts()
			<-ticker.C
		}
	}()
	log.Printf("[HOUR-LIMIT] silent cooldown recovery started (every 30s)")
}

func recoverSemrushHourlyCooldownAccounts() {
	db, err := openSemrushPanel()
	if err != nil {
		return
	}
	rows, err := db.Query(`SELECT a.id, a.name, a.cookie,
		CASE WHEN TRIM(COALESCE(p.endpoint,'')) != '' THEN p.endpoint ELSE COALESCE(a.proxy,'') END
		FROM accounts a
		LEFT JOIN proxies p ON p.id = a.proxy_id
		WHERE LOWER(a.status)='cooldown' AND TRIM(COALESCE(a.cookie,'')) != ''
		ORDER BY a.id ASC
		LIMIT 40`)
	if err != nil {
		return
	}
	type item struct {
		id    int
		name  string
		raw   string
		proxy string
	}
	var list []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.name, &it.raw, &it.proxy) == nil {
			list = append(list, it)
		}
	}
	rows.Close()
	for _, it := range list {
		cookieHdr := cookieHeaderFromStored(it.raw)
		ok, stillLimited, reason := probeSemrushHourlyLimit(cookieHdr, it.proxy)
		now := time.Now().UTC().Format(time.RFC3339)
		if ok {
			_, _ = db.Exec(`UPDATE accounts SET status='active', failure_count=0, last_used_at=? WHERE id=? AND LOWER(status)='cooldown'`, now, it.id)
			log.Printf("[HOUR-LIMIT] recovered account id=%d name=%s -> active", it.id, it.name)
			continue
		}
		if stillLimited {
			continue
		}
		// Cookie dead while in hourly cooldown → mark logged_out so operators can refresh.
		if reason == "logged_out" || reason == "redirect_login" || strings.HasPrefix(reason, "status_") {
			_, _ = db.Exec(`UPDATE accounts SET status='logged_out', last_used_at=? WHERE id=? AND LOWER(status)='cooldown'`, now, it.id)
			log.Printf("[HOUR-LIMIT] account id=%d name=%s cooldown → logged_out (%s)", it.id, it.name, reason)
		}
	}
}
