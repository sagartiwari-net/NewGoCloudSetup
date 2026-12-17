package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode"
)

type ahrefsLimitHit struct {
	key      string
	label    string
	action   string
	target   string
	amount   int
	reset    int
	family   string
	isExport bool
	page     bool
}

func ahrefsLimitHitFor(r *http.Request, body []byte) (ahrefsLimitHit, bool) {
	path := r.URL.Path
	if path == "/v4/baTable" && r.Method == http.MethodPost {
		n := parseBatchTargetCount(body)
		amount := batchAnalysisCreditCost(n)
		if amount < 1 {
			amount = 1
		}
		hit := ahrefsLimitHit{key: "credits", label: "Credits", action: "Batch analysis", target: path, amount: amount, reset: 1, family: path}
		hit.target = ahrefsUsageLabel(r, body, hit.action)
		return hit, true
	}
	if ahrefsExportPath(path) {
		// One family for every CSV download so parallel Export URLs from one click
		// share the same short dedupe window (see ahrefsDuplicateBill).
		hit := ahrefsLimitHit{key: "exports", label: "Exports", action: "Export", target: path, amount: 0, reset: 7, family: "export-csv", isExport: true}
		hit.target = ahrefsUsageLabel(r, body, hit.action)
		return hit, true
	}
	action, family, ok := ahrefsCreditPath(path, r.URL.RawQuery, r.Referer())
	if !ok {
		return ahrefsLimitHit{}, false
	}
	hit := ahrefsLimitHit{key: "credits", label: "Credits", action: action, target: path, amount: 1, reset: 1, family: family}
	hit.target = ahrefsUsageLabel(r, body, action)
	return hit, true
}

func ahrefsUsageLabel(r *http.Request, body []byte, action string) string {
	domain, keyword, report := "", "", ""
	note := func(raw string) {
		if strings.TrimSpace(raw) == "" {
			return
		}
		var parsed interface{}
		if json.Unmarshal([]byte(raw), &parsed) == nil {
			ahrefsWalkTarget(parsed, &domain, &keyword)
			return
		}
		if domain == "" && keyword == "" {
			cleaned := ahrefsCleanTarget(raw)
			if strings.Contains(cleaned, ".") && !strings.Contains(cleaned, " ") {
				domain = cleaned
			} else if keyword == "" {
				keyword = strings.TrimSpace(raw)
			}
		}
	}
	if r != nil {
		q := r.URL.Query()
		note(q.Get("input"))
		note(q.Get("target"))
		note(q.Get("keyword"))
		note(q.Get("q"))
		note(q.Get("search"))
		if ref := strings.TrimSpace(r.Referer()); ref != "" {
			if u, err := url.Parse(ref); err == nil {
				note(u.Query().Get("keyword"))
				note(u.Query().Get("target"))
				note(u.Query().Get("q"))
				note(u.Query().Get("input"))
				if report == "" {
					report = ahrefsReportTipFromPath(u.Path)
				}
			}
		}
		if report == "" {
			report = ahrefsReportTipFromPath(r.URL.Path)
		}
	}
	if len(body) > 0 && len(body) < 1<<20 {
		note(string(body))
	}
	parts := make([]string, 0, 3)
	if keyword != "" {
		parts = append(parts, keyword)
	} else if domain != "" {
		parts = append(parts, domain)
	}
	if report != "" {
		parts = append(parts, report)
	}
	if len(parts) == 0 {
		return action
	}
	label := action + " · " + strings.Join(parts, " · ")
	if len(label) > 180 {
		label = label[:180]
	}
	return label
}

func ahrefsReportTipFromPath(path string) string {
	path = strings.ToLower(path)
	switch {
	case strings.Contains(path, "matching") || strings.Contains(path, "/ideas"):
		return "matching terms"
	case strings.Contains(path, "related"):
		return "related terms"
	case strings.Contains(path, "search-suggestions") || strings.Contains(path, "suggestions"):
		return "search suggestions"
	case strings.Contains(path, "also-rank"):
		return "also rank for"
	case strings.Contains(path, "organic-keywords"):
		return "organic keywords"
	case strings.Contains(path, "top-pages"):
		return "top pages"
	case strings.Contains(path, "backlink"):
		return "backlinks"
	case strings.Contains(path, "refdomain") || strings.Contains(path, "referring"):
		return "referring domains"
	case strings.Contains(path, "overview"):
		return "overview"
	default:
		return ""
	}
}

func ahrefsWalkTarget(v interface{}, domain, keyword *string) {
	switch t := v.(type) {
	case map[string]interface{}:
		for key, val := range t {
			text, _ := val.(string)
			switch strings.ToLower(key) {
			case "url", "protocollessurl", "domain":
				if *domain == "" && text != "" {
					*domain = ahrefsCleanTarget(text)
				}
			case "target":
				if *domain == "" && text != "" && !strings.EqualFold(text, "subdomains") && !strings.EqualFold(text, "prefix") && !strings.EqualFold(text, "exact") {
					*domain = ahrefsCleanTarget(text)
				}
			case "keyword", "searchterm", "q", "query", "search", "seedkeyword", "seed":
				if *keyword == "" && text != "" {
					*keyword = strings.TrimSpace(text)
				}
			}
			ahrefsWalkTarget(val, domain, keyword)
		}
	case []interface{}:
		for _, item := range t {
			ahrefsWalkTarget(item, domain, keyword)
		}
	}
}

func ahrefsCleanTarget(s string) string {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "https://")
	s = strings.TrimPrefix(s, "http://")
	s = strings.TrimSuffix(s, "/")
	return s
}

func ahrefsExportPath(path string) bool {
	lower := strings.ToLower(path)
	// Status / settings / create calls are not the CSV download itself.
	for _, skip := range []string{
		"exportsettings", "tkgetexport", "exportprogress", "exportstatus",
		"exportjob", "createexport", "getexportstatus", "exporthistory",
	} {
		if strings.Contains(lower, skip) {
			return false
		}
	}
	return strings.Contains(path, "Export") || strings.Contains(path, "export")
}

func ahrefsCreditPath(path, rawQuery, referer string) (action, family string, ok bool) {
	if strings.Contains(referer, "/site-explorer/overview") {
		switch path {
		case "/v4/seGetMetrics", "/v4/seGetDomainRating", "/v4/seBacklinksStats", "/v4/seTrafficSummary", "/v4/seGetPageInfo":
			return "Site Explorer overview", "se-overview", true
		}
	}
	switch path {
	case "/v4/keGetTopPositionsHistory":
		if !strings.Contains(rawQuery, "consumeLimitFor") {
			return "", "", false
		}
		return "Keyword overview", "ke-overview", true
	case "/v4/keIdeas":
		return "Keyword ideas", "ke-ideas", true
	case "/v4/keGetTrafficByDomains":
		return "Keyword traffic domains", "ke-traffic-domains", true
	case "/v4/keGetTrafficByPages":
		return "Keyword traffic pages", "ke-traffic-pages", true
	case "/v4/keAdsByDomains":
		return "Keyword ads", "ke-ads", true
	case "/v4/seGetOrganicKeywords", "/v4/seGetOrganicKeywordsSigned":
		return "Organic keywords", "se-organic", true
	case "/v4/seGetOrganicPositions", "/v4/seGetPositionsHistory", "/v4/seSerpOverview":
		return "Organic positions", "se-positions", true
	case "/v4/seGetTopPages":
		return "Top pages", "se-top-pages", true
	case "/v4/seGetOrganicCompetitors":
		return "Organic competitors", "se-competitors", true
	case "/v4/seBacklinks":
		return "Backlinks", path, true
	case "/v4/seBacklinksGroup":
		return "Backlinks group", path, true
	case "/v4/seBrokenBacklinks":
		return "Broken backlinks", path, true
	case "/v4/seRefdomains":
		return "Referring domains", path, true
	case "/v4/seAnchors":
		return "Anchors", path, true
	case "/v4/seAuthors":
		return "Authors", path, true
	case "/v4/seRefIPs":
		return "Referring IPs", path, true
	case "/v4/seLinkedAnchors":
		return "Linked anchors", path, true
	case "/v4/seGetPositionsMovements":
		return "Position movements", path, true
	case "/v4/seGetSiteStructure":
		return "Site structure", path, true
	case "/v4/seGetHtmlSnapshot":
		return "HTML snapshot", path, true
	case "/v4/seGetPaidKeywordsV2":
		return "Paid keywords", path, true
	case "/v4/seGetAdsV2":
		return "Ads", path, true
	case "/v4/ceSearchResults":
		return "Content search", path, true
	case "/v4/ceAuthorsReport":
		return "Content authors", path, true
	case "/v4/ceWebsitesReport":
		return "Content websites", path, true
	case "/v4/ceLanguagesReport":
		return "Content languages", path, true
	case "/v4/ceSearchDetailsKeywords":
		return "Content detail", "ce-detail", true
	case "/v4/cmCreateDocument":
		return "Content Helper document", path, true
	case "/v4/cmSelectCompetitors":
		return "Content Helper competitors", path, true
	case "/v4/caGetKeywords":
		return "Keyword comparison", path, true
	case "/v4/caLinkIntersect":
		return "Link Intersect", path, true
	case "/v4/brGetOverviewStats":
		return "Brand overview", path, true
	case "/v4/brGetSearchDemand":
		return "Brand search demand", path, true
	case "/v4/brGetWebVisibility":
		return "Brand web", path, true
	case "/v4/brGetYoutubeVisibility":
		return "Brand YouTube", path, true
	case "/v4/brGetTikTokResults":
		return "Brand TikTok", path, true
	case "/v4/brGetRedditResults":
		return "Brand Reddit", path, true
	case "/v4/brGetReportsShareOfVoice":
		return "Brand share of voice", path, true
	case "/v4/saGetProject":
		return "Open site audit", path, true
	case "/v4/saDeTable":
		return "Site audit pages", path, true
	case "/v4/saGetUrlDetails":
		return "Site audit URL", path, true
	case "/v4/saGetCrawlLog":
		return "Site audit crawl log", path, true
	case "/v4/saTimeframesMetrics":
		return "Site audit timeframe", path, true
	default:
		return "", "", false
	}
}

func ahrefsExportAsk(r *http.Request, body []byte) int {
	if r != nil {
		if n := ahrefsParamSize(r.URL.Query().Get("input")); n > 0 {
			return n
		}
	}
	if n := ahrefsParamSize(string(body)); n > 0 {
		return n
	}
	return 0
}

func ahrefsParamSize(raw string) int {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	var v interface{}
	if json.Unmarshal([]byte(raw), &v) != nil {
		return 0
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		return 0
	}
	params, ok := m["params"].(map[string]interface{})
	if !ok {
		return 0
	}
	n, ok := params["size"].(float64)
	if !ok || n < 1 {
		return 0
	}
	return int(n)
}

func ahrefsLimitMessage(hit ahrefsLimitHit, used, limit, ask int) string {
	left := limit - used
	if left < 0 {
		left = 0
	}
	if hit.isExport {
		if ask > 0 {
			return fmt.Sprintf("This export needs %d rows, but only %d are left.", ask, left)
		}
		return "Weekly export limit reached."
	}
	return "Daily credit limit reached."
}

func withUTF8CSVBom(body []byte) []byte {
	if len(body) >= 3 && body[0] == 0xEF && body[1] == 0xBB && body[2] == 0xBF {
		return body
	}
	if len(body) >= 2 && ((body[0] == 0xFF && body[1] == 0xFE) || (body[0] == 0xFE && body[1] == 0xFF)) {
		return body
	}
	out := make([]byte, 0, len(body)+3)
	out = append(out, 0xEF, 0xBB, 0xBF)
	return append(out, body...)
}

func chartExportName(linkName, title, page string) string {
	if base := cleanExportBase(strings.TrimSuffix(strings.TrimSuffix(linkName, ".csv"), ".CSV")); base != "" && !exportUUIDName(base) {
		return base + ".csv"
	}
	target, report := exportTargetReport(page)
	cleaned := cleanExportBase(stripAhrefsBrand(title))
	if cleaned != "" && !genericExportTitle(cleaned) && (target == "" || strings.Contains(strings.ToLower(cleaned), strings.ToLower(target))) {
		return cleaned + ".csv"
	}
	base := target
	if target != "" && report != "" {
		base = target + " - " + report
	} else if base == "" {
		base = report
	}
	if base == "" {
		base = cleaned
	}
	if base == "" {
		base = "ahrefs-chart"
	}
	return cleanExportBase(base) + ".csv"
}

func stripAhrefsBrand(title string) string {
	title = strings.TrimSpace(title)
	for _, sep := range []string{" | ", " - ", " – ", " — "} {
		if i := strings.LastIndex(strings.ToLower(title), strings.ToLower(sep+"ahrefs")); i > 0 {
			title = strings.TrimSpace(title[:i])
		}
		lower := strings.ToLower(title)
		prefix := "ahrefs" + strings.ToLower(sep)
		if strings.HasPrefix(lower, prefix) {
			title = strings.TrimSpace(title[len(prefix):])
		}
	}
	return title
}

func genericExportTitle(title string) bool {
	switch strings.ToLower(strings.TrimSpace(title)) {
	case "", "ahrefs", "dashboard", "overview", "site explorer", "keywords explorer", "content explorer", "site audit", "rank tracker":
		return true
	default:
		return false
	}
}

func exportUUIDName(name string) bool {
	n := strings.ReplaceAll(strings.ToLower(name), "-", "")
	if len(n) < 16 {
		return false
	}
	for _, r := range n {
		if (r < '0' || r > '9') && (r < 'a' || r > 'f') {
			return false
		}
	}
	return true
}

func exportTargetReport(page string) (target, report string) {
	u, err := url.Parse(page)
	if err != nil {
		return "", ""
	}
	q := u.Query()
	raw := q.Get("target")
	if raw == "" {
		raw = q.Get("keyword")
	}
	if raw == "" {
		raw = q.Get("url")
	}
	target = cleanExportTarget(raw)
	skip := map[string]bool{
		"site-explorer": true, "keywords-explorer": true, "content-explorer": true,
		"content-helper": true, "competitive-analysis": true, "rank-tracker": true,
		"web-analytics": true, "brand-radar": true, "site-audit": true,
		"subdomains": true, "prefix": true, "exact": true, "domain": true, "path": true,
		"live": true, "both": true, "google": true, "overview": true,
	}
	var names []string
	for _, bit := range strings.Split(u.Path, "/") {
		bit = strings.ToLower(strings.TrimSpace(bit))
		if bit == "" || skip[bit] || (len(bit) > 1 && bit[0] == 'v' && isDigits(bit[1:])) || (len(bit) == 2 && bit != "dr") {
			continue
		}
		names = append(names, exportWords(strings.ReplaceAll(bit, "-", " ")))
	}
	if len(names) > 0 {
		report = names[len(names)-1]
	}
	return target, report
}

func cleanExportTarget(raw string) string {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(strings.TrimPrefix(raw, "https://"), "http://")
	raw = strings.Trim(raw, "/")
	if i := strings.IndexAny(raw, "/?#"); i >= 0 {
		raw = raw[:i]
	}
	return cleanExportBase(raw)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func exportWords(s string) string {
	parts := strings.Fields(s)
	for i, part := range parts {
		rs := []rune(part)
		if len(rs) == 0 {
			continue
		}
		rs[0] = unicode.ToUpper(rs[0])
		parts[i] = string(rs)
	}
	return strings.Join(parts, " ")
}

func cleanExportBase(s string) string {
	s = strings.Map(func(r rune) rune {
		switch r {
		case '/', '\\', ':', '*', '?', '"', '<', '>', '|':
			return ' '
		}
		if r < 32 {
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	s = strings.Trim(s, " .-_")
	if len([]rune(s)) > 80 {
		s = string([]rune(s)[:80])
		s = strings.Trim(s, " .-_")
	}
	return s
}

func ahrefsCSVRows(body []byte) int {
	if len(body) == 0 {
		return 0
	}
	var lines int
	switch {
	case len(body) >= 2 && body[0] == 0xff && body[1] == 0xfe:
		lines = bytes.Count(body, []byte{0x0a, 0x00})
		if body[len(body)-2] != 0x0a || body[len(body)-1] != 0x00 {
			lines++
		}
	case len(body) >= 2 && body[0] == 0xfe && body[1] == 0xff:
		lines = bytes.Count(body, []byte{0x00, 0x0a})
		if body[len(body)-2] != 0x00 || body[len(body)-1] != 0x0a {
			lines++
		}
	default:
		lines = bytes.Count(body, []byte("\n"))
		if body[len(body)-1] != '\n' {
			lines++
		}
	}
	if lines > 0 {
		lines--
	}
	if lines < 0 {
		return 0
	}
	return lines
}

type ahrefsMeter struct {
	used  int
	limit int
}

func ahrefsMeterView(username, key string, fallbackLimit, resetDays int) (ahrefsMeter, int, bool) {
	return ahrefsMeterViewOnHost(username, loadConfig().PublicHost, key, fallbackLimit, resetDays)
}

// ahrefsPreferredPanelUserID picks one panel_users row when duplicates exist.
// Prefer custom expiry / is_custom meters / show visibility, then newest id.
func ahrefsPreferredPanelUserID(db *sql.DB, websiteID int, username string) int {
	if db == nil || websiteID == 0 || username == "" {
		return 0
	}
	var userID int
	err := db.QueryRow(`SELECT u.id FROM panel_users u
		WHERE u.website_id=? AND u.username=?
		ORDER BY
			CASE WHEN COALESCE(u.custom_limit_expire_at,'') <> '' THEN 1 ELSE 0 END DESC,
			CASE WHEN EXISTS (SELECT 1 FROM user_meters m WHERE m.user_id=u.id AND m.is_custom=1) THEN 1 ELSE 0 END DESC,
			CASE WHEN LOWER(COALESCE(u.limit_visibility,''))='show' THEN 1 ELSE 0 END DESC,
			u.id DESC
		LIMIT 1`, websiteID, username).Scan(&userID)
	if err != nil {
		return 0
	}
	return userID
}

func ahrefsMeterViewOnHost(username, requestHost, key string, fallbackLimit, resetDays int) (ahrefsMeter, int, bool) {
	view := ahrefsMeter{limit: fallbackLimit}
	_ = resetDays
	if username == "" {
		return view, 0, false
	}
	db, err := openAhrefsPanel()
	if err != nil {
		return view, 0, false
	}
	var websiteID int
	var raw string
	websiteID = ahrefsWebsiteIDForUser(db, username, requestHost)
	err = db.QueryRow(`SELECT COALESCE(default_limits_json, '{}') FROM websites WHERE id=?`, websiteID).Scan(&raw)
	if err != nil || websiteID == 0 {
		return view, 0, false
	}
	limits := map[string]int{}
	_ = json.Unmarshal([]byte(raw), &limits)
	if n, ok := limits[key]; ok {
		view.limit = n
	}
	userID := ahrefsPreferredPanelUserID(db, websiteID, username)
	if userID == 0 {
		return view, websiteID, true
	}
	var meterID, meterLimit, meterUsed, custom int
	err = db.QueryRow(`SELECT COALESCE(m.id, 0), COALESCE(m."limit", 0), COALESCE(m.used, 0), COALESCE(m.is_custom, 0)
		FROM user_meters m WHERE m.user_id=? AND m."key"=?`, userID, key).Scan(&meterID, &meterLimit, &meterUsed, &custom)
	if err == nil && meterID > 0 {
		view.used = meterUsed
		view.limit = meterLimit
	}
	return view, websiteID, true
}

func ahrefsSaveUsage(username string, hit ahrefsLimitHit) {
	_ = ahrefsSaveUsageOnHost(username, loadConfig().PublicHost, hit)
}

// ahrefsSaveUsageOnHost bills the hit and reports whether it was really counted (false = skipped).
func ahrefsSaveUsageOnHost(username, requestHost string, hit ahrefsLimitHit) bool {
	if username == "" || hit.amount < 1 {
		return false
	}
	// Do not dedupe exports by size/time — intentional same-size exports must each bill.
	// Keyword Explorer double-count is fixed by skipping chart-export rewrap billing.
	if ahrefsDuplicateBill(username+"\n"+hit.family+"\n"+hit.target, hit.family) {
		log.Printf("[LIMITS] skip duplicate %s +%d user=%s action=%s", hit.key, hit.amount, username, hit.action)
		return false
	}
	db, err := openAhrefsPanel()
	if err != nil {
		log.Printf("[LIMITS] panel open failed: %v", err)
		return false
	}
	websiteID := ahrefsWebsiteIDForUser(db, username, requestHost)
	if websiteID == 0 {
		return false
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`INSERT INTO usage_events (website_id, username, limit_key, limit_label, reset_days, action, target_path, amount, timestamp) VALUES (?,?,?,?,?,?,?,?,?)`,
		websiteID, username, hit.key, hit.label, hit.reset, hit.action, hit.target, hit.amount, now)
	if err != nil {
		log.Printf("[LIMITS] usage insert failed user=%s action=%s: %v", username, hit.action, err)
		return false
	}
	userID := ahrefsPreferredPanelUserID(db, websiteID, username)
	if userID == 0 {
		res, insertErr := db.Exec(`INSERT INTO panel_users (website_id, username, status, custom_limit_expire_at) VALUES (?,?,?,NULL)`, websiteID, username, "active")
		if insertErr != nil {
			return false
		}
		id, _ := res.LastInsertId()
		userID = int(id)
	}
	// Atomic cap: refuse increment that would exceed a positive limit (race-safe).
	res, err := db.Exec(`UPDATE user_meters SET used = used + ? WHERE user_id=? AND "key"=? AND ("limit" < 0 OR used + ? <= "limit")`,
		hit.amount, userID, hit.key, hit.amount)
	changed := int64(0)
	if err == nil && res != nil {
		changed, _ = res.RowsAffected()
	}
	if err != nil || changed == 0 {
		var exists int
		_ = db.QueryRow(`SELECT COUNT(*) FROM user_meters WHERE user_id=? AND "key"=?`, userID, hit.key).Scan(&exists)
		if exists > 0 {
			log.Printf("[LIMITS] skip over-cap %s +%d user=%s", hit.key, hit.amount, username)
			return false
		}
		view, _, _ := ahrefsMeterViewOnHost(username, requestHost, hit.key, 0, hit.reset)
		next := view.used + hit.amount
		if view.limit > 0 && next > view.limit {
			log.Printf("[LIMITS] skip over-cap insert %s +%d user=%s limit=%d", hit.key, hit.amount, username, view.limit)
			return false
		}
		_, _ = db.Exec(`INSERT INTO user_meters (user_id, "key", label, reset_days, used, "limit", is_custom) VALUES (?,?,?,?,?,?,0)`,
			userID, hit.key, hit.label, hit.reset, next, view.limit)
	}
	log.Printf("[LIMITS] %s +%d user=%s action=%s", hit.key, hit.amount, username, hit.action)
	if hit.key == "credits" && !hit.isExport {
		ahrefsNoteCreditCharge(username, websiteID, hit.amount, hit.family, hit.action, hit.target, "")
	}
	return true
}

type ahrefsBillStamp struct {
	at     time.Time
	page   bool
	paired bool
}

var (
	ahrefsBillMu     sync.Mutex
	ahrefsBillRecent = map[string]ahrefsBillStamp{}
)

func ahrefsDuplicateBill(key, family string) bool {
	ahrefsBillMu.Lock()
	defer ahrefsBillMu.Unlock()
	window := 800 * time.Millisecond
	if family == "se-overview" {
		window = 2 * time.Minute
	}
	if last, ok := ahrefsBillRecent[key]; ok && time.Since(last.at) < window {
		return true
	}
	ahrefsBillRecent[key] = ahrefsBillStamp{at: time.Now()}
	return false
}

// ahrefsSwitchReasonFromBody detects login / ban / expired-plan walls that require
// rotating to the next mapped Ahrefs account. bodyLower must already be lowercased.
func ahrefsSwitchReasonFromBody(bodyLower string) (reason string, ok bool) {
	switch {
	case strings.Contains(bodyLower, "sign in to ahrefs"),
		strings.Contains(bodyLower, "sign in to your account"):
		return "sign in to your account", true
	case strings.Contains(bodyLower, "/user/login") && strings.Contains(bodyLower, "/pricing?utm_source=dashboard"):
		return "sign in and sign up shown", true
	case strings.Contains(bodyLower, "suspicious activity"),
		strings.Contains(bodyLower, "suspicious_activity"),
		strings.Contains(bodyLower, "temporarily restricted"),
		strings.Contains(bodyLower, "potential violations"):
		return "suspicious activity detected", true
	case strings.Contains(bodyLower, "domain not verified"),
		strings.Contains(bodyLower, "only check verified domains"),
		strings.Contains(bodyLower, "subscribe to a premium plan") && strings.Contains(bodyLower, "free plan"),
		strings.Contains(bodyLower, "verify ownership") && strings.Contains(bodyLower, "free plan"):
		return "domain not verified / plan expired", true
	case strings.Contains(bodyLower, "see pricing") && strings.Contains(bodyLower, "/pricing"),
		strings.Contains(bodyLower, "see pricing") && strings.Contains(bodyLower, "verify ownership"),
		strings.Contains(bodyLower, "see_pricing"):
		return "account plan downgraded to free / see pricing shown", true
	default:
		return "", false
	}
}

func ahrefsUsableResult(body []byte) bool {
	trimmed := bytes.TrimSpace(body)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return false
	}
	sample := trimmed
	if len(sample) > 65536 {
		sample = sample[:65536]
	}
	lower := strings.ToLower(string(sample))
	if _, bad := ahrefsSwitchReasonFromBody(lower); bad {
		return false
	}
	if trimmed[0] == '{' && len(trimmed) <= 65536 {
		var obj map[string]interface{}
		if json.Unmarshal(trimmed, &obj) == nil {
			if _, ok := obj["error"]; ok {
				return false
			}
			if _, ok := obj["errors"]; ok {
				return false
			}
		}
	}
	return true
}

func ahrefsReadLimitBody(r *http.Request) []byte {
	if r.Body == nil || r.Method != http.MethodPost {
		return nil
	}
	_, _, credit := ahrefsCreditPath(r.URL.Path, r.URL.RawQuery, r.Referer())
	if !credit && r.URL.Path != "/v4/baTable" && !ahrefsExportPath(r.URL.Path) {
		return nil
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	_ = r.Body.Close()
	r.Body = io.NopCloser(bytes.NewReader(body))
	if err != nil {
		return nil
	}
	return body
}

func ahrefsBlockLimit(w http.ResponseWriter, r *http.Request, hit ahrefsLimitHit, used, limit, ask int) {
	message := ahrefsLimitMessage(hit, used, limit, ask)
	log.Printf("[LIMITS] blocked %s user path=%s used=%d limit=%d ask=%d", hit.key, r.URL.Path, used, limit, ask)
	if strings.HasPrefix(r.URL.Path, "/v4/") || strings.Contains(r.Header.Get("Accept"), "application/json") {
		code := "daily_credit_limit_reached"
		if hit.isExport {
			code = "weekly_export_limit_reached"
		}
		payload, _ := json.Marshal(map[string]interface{}{"error": code, "message": message, "used": used, "limit": limit, "requested": ask})
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write(payload)
		return
	}
	title := "Daily Limit Reached"
	if hit.isExport {
		title = "Export Limit Reached"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusForbidden)
	_, _ = w.Write([]byte(`<!DOCTYPE html><html><head><meta charset="UTF-8"><title>` + title + `</title>
<style>body{min-height:100vh;display:flex;align-items:center;justify-content:center;margin:0;background:#eef3f8;font-family:system-ui,sans-serif;color:#0f172a}
.card{width:min(440px,100%);background:#fff;border-radius:28px;box-shadow:0 24px 60px rgba(15,23,42,.08);padding:48px 36px;text-align:center}
h1{font-size:28px;margin:0 0 12px}p{color:#64748b;line-height:1.5}</style></head>
<body><div class="card"><h1>` + title + `</h1><p>` + message + `</p></div></body></html>`))
}
