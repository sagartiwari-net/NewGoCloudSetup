package main

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

type operator struct {
	ID       int
	Username string
	Role     string
	Status   string
}

func main() {
	db := openDB("data/panel.db")
	s := &server{db: db}
	mux := http.NewServeMux()
	s.routes(mux)
	// Default 18090 — avoid clash with other server apps on :8090 (e.g. payment-hub).
	// Override: PANEL_API_ADDR=127.0.0.1:8090
	addr := "127.0.0.1:18090"
	if v := strings.TrimSpace(os.Getenv("PANEL_API_ADDR")); v != "" {
		addr = v
	}
	go s.pollTelegramInbox()
	go s.pollTelegramNotices()
	go s.pollAutomation()
	go s.pollLogoutDetection()
	go s.pollMaintenance()
	go s.pollRecloudPool()
	go s.pollSemrushOfficialRanky()
	go s.pollSemrushHourlyCooldown()
	go s.pollUnknownHostReports()
	log.Printf("panel api on http://%s", addr)
	log.Fatal(http.ListenAndServe(addr, s.withCORS(mux)))
}

type server struct{ db *sql.DB }

func (s *server) withCORS(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		allow := strings.HasPrefix(origin, "http://localhost:") ||
			strings.HasPrefix(origin, "http://127.0.0.1:") ||
			origin == "https://panel.upays.in" ||
			origin == "http://panel.upays.in" ||
			origin == "https://panel.gt4rents.com" ||
			origin == "http://panel.gt4rents.com"
		if allow {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *server) routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/login", s.login)
	mux.HandleFunc("POST /api/logout", s.logout)
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("POST /api/password", s.changePassword)
	mux.HandleFunc("GET /api/dashboard", s.dashboard)
	mux.HandleFunc("GET /api/tools", s.listTools)
	mux.HandleFunc("POST /api/tools", s.saveTool)
	mux.HandleFunc("GET /api/websites/options", s.listWebsiteOptions)
	mux.HandleFunc("GET /api/websites", s.listWebsites)
	mux.HandleFunc("GET /api/websites/{id}", s.getWebsite)
	mux.HandleFunc("POST /api/websites/settings", s.saveWebsiteSettings)
	mux.HandleFunc("POST /api/websites/session", s.saveWebsiteSessions)
	mux.HandleFunc("POST /api/websites", s.saveWebsite)
	mux.HandleFunc("POST /api/websites/button-names", s.masterOnly(s.fillButtonNames))
	mux.HandleFunc("DELETE /api/websites", s.deleteWebsite)
	mux.HandleFunc("GET /api/recloud", s.masterOnly(s.listRecloud))
	mux.HandleFunc("GET /api/recloud/{id}", s.masterOnly(s.getRecloud))
	mux.HandleFunc("POST /api/recloud", s.masterOnly(s.saveRecloud))
	mux.HandleFunc("GET /api/cookie-links", s.listCookieLinks)
	mux.HandleFunc("GET /api/cookie-links/sources", s.cookieLinkSources)
	mux.HandleFunc("POST /api/cookie-links", s.saveCookieLink)
	mux.HandleFunc("DELETE /api/cookie-links", s.deleteCookieLink)
	mux.HandleFunc("GET /api/accounts", s.listAccounts)
	mux.HandleFunc("GET /api/accounts/{id}", s.getAccount)
	mux.HandleFunc("POST /api/accounts", s.saveAccount)
	mux.HandleFunc("DELETE /api/accounts", s.deleteAccount)
	mux.HandleFunc("POST /api/accounts/bulk-delete", s.bulkDeleteAccounts)
	mux.HandleFunc("POST /api/accounts/proxy", s.assignProxy)
	mux.HandleFunc("POST /api/accounts/user-agent", s.assignUserAgent)
	mux.HandleFunc("GET /api/account-pool", s.listAccountPool)
	mux.HandleFunc("GET /api/account-pool/options", s.accountPoolOptions)
	mux.HandleFunc("GET /api/account-pool/access", s.accountPoolAccess)
	mux.HandleFunc("GET /api/account-pool/analytics", s.accountPoolAnalytics)
	mux.HandleFunc("POST /api/account-pool", s.saveAccountPool)
	mux.HandleFunc("POST /api/account-pool/bulk", s.bulkAddAccountPool)
	mux.HandleFunc("DELETE /api/account-pool", s.deleteAccountPool)
	mux.HandleFunc("POST /api/account-pool/{id}/test", s.testAccountPool)
	mux.HandleFunc("POST /api/account-pool/switch", s.switchAccountPool)
	mux.HandleFunc("GET /api/internal/pool/active", s.internalPoolActive)
	mux.HandleFunc("POST /api/internal/pool/failover", s.internalPoolFailover)
	mux.HandleFunc("POST /api/internal/pool/redeem", s.internalPoolRedeem)
	mux.HandleFunc("POST /api/internal/pool/bind-device", s.internalPoolBindDevice)
	mux.HandleFunc("POST /api/internal/pool/check-session", s.internalPoolCheckSession)
	mux.HandleFunc("POST /api/internal/pool/record-usage", s.internalPoolRecordUsage)
	mux.HandleFunc("GET /api/recloud-pool/access", s.recloudPoolAccess)
	mux.HandleFunc("GET /api/recloud-pool", s.listRecloudPool)
	mux.HandleFunc("POST /api/recloud-pool", s.saveRecloudPoolSlot)
	mux.HandleFunc("POST /api/recloud-pool/check", s.checkRecloudPoolSlots)
	mux.HandleFunc("POST /api/recloud-pool/run-automation", s.runRecloudPoolAllAutomation)
	mux.HandleFunc("POST /api/recloud-pool/{id}/run-automation", s.runRecloudPoolSlotAutomation)
	mux.HandleFunc("GET /api/recloud-pool/{id}/cookie", s.getRecloudPoolSlotCookie)
	mux.HandleFunc("DELETE /api/recloud-pool/{id}", s.deleteRecloudPoolSlot)
	mux.HandleFunc("GET /api/internal/recloud-pool/slots", s.internalRecloudPoolSlots)
	mux.HandleFunc("GET /api/internal/recloud-pool/slot", s.internalRecloudPoolSlot)
	mux.HandleFunc("POST /api/internal/recloud-pool/failover", s.internalRecloudPoolFailover)
	mux.HandleFunc("POST /api/internal/recloud-pool/bind-session-slot", s.internalRecloudPoolBindSessionSlot)
	mux.HandleFunc("GET /api/semrush-official-pool", s.listSemrushOfficialPool)
	mux.HandleFunc("POST /api/semrush-official-pool", s.saveSemrushOfficialSlot)
	mux.HandleFunc("GET /api/semrush-official-pool/config", s.getSemrushOfficialConfig)
	mux.HandleFunc("POST /api/semrush-official-pool/config", s.saveSemrushOfficialConfig)
	mux.HandleFunc("DELETE /api/semrush-official-pool/{id}", s.deleteSemrushOfficialSlot)
	mux.HandleFunc("GET /api/semrush-official-pool/{id}/cookie", s.getSemrushOfficialSlotCookie)
	mux.HandleFunc("POST /api/semrush-official-pool/{id}/show-limit", s.toggleSemrushOfficialShowLimit)
	mux.HandleFunc("POST /api/semrush-official-pool/sync-ranky", s.syncRankyToolsOfficialEndpoint)
	mux.HandleFunc("GET /api/internal/semrush-official-pool/slots", s.internalSemrushOfficialSlots)
	mux.HandleFunc("POST /api/internal/semrush-official-pool/failover", s.internalSemrushOfficialFailover)
	mux.HandleFunc("GET /api/users", s.listUsers)
	mux.HandleFunc("GET /api/directory-users", s.listDirectoryUsers)
	mux.HandleFunc("POST /api/users", s.saveUser)
	mux.HandleFunc("DELETE /api/users", s.deleteUser)
	mux.HandleFunc("POST /api/users/{id}/reset", s.resetUser)
	mux.HandleFunc("GET /api/sessions", s.listSessions)
	mux.HandleFunc("POST /api/sessions", s.openSession)
	mux.HandleFunc("POST /api/sessions/assign", s.assignSession)
	mux.HandleFunc("DELETE /api/sessions", s.endSession)
	mux.HandleFunc("GET /api/quota", s.listQuota)
	mux.HandleFunc("GET /api/logins", s.listLogins)
	mux.HandleFunc("DELETE /api/logins", s.clearLogins)
	mux.HandleFunc("GET /api/switches", s.listSwitches)
	mux.HandleFunc("DELETE /api/switches", s.clearSwitches)
	mux.HandleFunc("GET /api/logouts", s.listLogouts)
	mux.HandleFunc("DELETE /api/logouts", s.clearLogouts)
	mux.HandleFunc("GET /api/extension-events", s.listExtensionEvents)
	mux.HandleFunc("DELETE /api/extension-events", s.clearExtensionEvents)
	mux.HandleFunc("GET /api/analytics/summary", s.analyticsSummary)
	mux.HandleFunc("GET /api/ahrefs-cache/stats", s.ahrefsCacheStats)
	mux.HandleFunc("GET /api/ahrefs-cache/logs", s.ahrefsCacheLogs)
	mux.HandleFunc("POST /api/ahrefs-cache/logs/clear", s.clearAhrefsCacheLogs)
	mux.HandleFunc("GET /api/ahrefs-cache/users", s.ahrefsCacheUsers)
	mux.HandleFunc("GET /api/user-report", s.userReport)
	mux.HandleFunc("GET /api/user-report/events", s.userReportEvents)
	mux.HandleFunc("GET /api/ip-report", s.ipReport)
	mux.HandleFunc("GET /api/automate-tasks", s.masterOnly(s.listAutomate))
	mux.HandleFunc("GET /api/ingest-logs", s.emptyPage)
	mux.HandleFunc("GET /api/products", s.listProducts)
	mux.HandleFunc("POST /api/products/bulk", s.bulkProductIDs)
	mux.HandleFunc("POST /api/products", s.saveProduct)
	mux.HandleFunc("DELETE /api/products", s.deleteID("products"))
	mux.HandleFunc("GET /api/violations", s.listViolations)
	mux.HandleFunc("GET /api/security", s.listSecurity)
	mux.HandleFunc("GET /api/blocked-ips", s.listBlocked)
	mux.HandleFunc("POST /api/blocked-ips", s.blockIP)
	mux.HandleFunc("DELETE /api/blocked-ips", s.deleteID("blocked_ips"))
	mux.HandleFunc("GET /api/proxies", s.listProxies)
	mux.HandleFunc("POST /api/proxies", s.saveProxy)
	mux.HandleFunc("DELETE /api/proxies", s.deleteID("proxies"))
	mux.HandleFunc("GET /api/user-agents", s.listAgents)
	mux.HandleFunc("POST /api/user-agents", s.saveAgent)
	mux.HandleFunc("DELETE /api/user-agents", s.deleteID("user_agents"))
	mux.HandleFunc("GET /api/resellers", s.listResellers)
	mux.HandleFunc("POST /api/resellers", s.saveReseller)
	mux.HandleFunc("DELETE /api/resellers", s.deleteReseller)
	mux.HandleFunc("GET /api/telegram/settings", s.masterOnly(s.telegramSettings))
	mux.HandleFunc("POST /api/telegram/token", s.masterOnly(s.saveSetting("bot_token")))
	mux.HandleFunc("POST /api/telegram/repeat", s.masterOnly(s.saveRepeat))
	mux.HandleFunc("GET /api/telegram/templates", s.masterOnly(s.telegramTemplates))
	mux.HandleFunc("POST /api/telegram/templates", s.masterOnly(s.saveTemplates))
	mux.HandleFunc("GET /api/telegram/destinations", s.masterOnly(s.listDestinations))
	mux.HandleFunc("POST /api/telegram/destinations", s.masterOnly(s.saveDestination))
	mux.HandleFunc("DELETE /api/telegram/destinations", s.masterOnly(s.deleteDestination))
	mux.HandleFunc("GET /api/telegram/routes", s.masterOnly(s.listRoutes))
	mux.HandleFunc("POST /api/telegram/routes", s.masterOnly(s.saveRoute))
	mux.HandleFunc("GET /api/telegram/inbox", s.masterOnly(s.listTelegramInbox))
	mux.HandleFunc("POST /api/telegram/inbox/delete", s.masterOnly(s.deleteTelegramInbox))
	mux.HandleFunc("GET /api/telegram/deliveries", s.masterOnly(s.listDeliveries))
	mux.HandleFunc("DELETE /api/telegram/deliveries", s.masterOnly(s.clearDeliveries))
	mux.HandleFunc("GET /api/spam-reports", s.listSpamReports)
	mux.HandleFunc("POST /api/spam-rule", s.saveSpamRule)
	mux.HandleFunc("GET /api/websites/{id}/next-account", s.nextAccount)
	mux.HandleFunc("POST /api/websites/{id}/use-account", s.useAccount)
	mux.HandleFunc("POST /api/sessions/check", s.checkSession)
	mux.HandleFunc("POST /api/host-reports", s.hostReport)
	mux.HandleFunc("GET /api/host-reports", s.listHostReports)
	mux.HandleFunc("GET /api/access-check", s.accessCheck)
	mux.HandleFunc("POST /api/access", s.openAccess)
	mux.HandleFunc("GET /api/access-sites", s.masterOnly(s.listAccessSites))
	mux.HandleFunc("POST /api/access-sites", s.masterOnly(s.saveAccessSite))
	mux.HandleFunc("DELETE /api/access-sites", s.masterOnly(s.deleteAccessSite))
	mux.HandleFunc("POST /api/access/handoff", s.accessHandoff)
	mux.HandleFunc("GET /api/access-rejects", s.listAccessRejects)
	mux.HandleFunc("DELETE /api/access-rejects", s.clearAccessRejects)
	mux.HandleFunc("GET /api/access-alerts", s.accessAlerts)
	mux.HandleFunc("POST /api/access-alerts", s.saveAccessAlerts)
	mux.HandleFunc("GET /api/my-automation", s.listMyAutomation)
	mux.HandleFunc("GET /api/my-automation/logs", s.listMyAutomationLogs)
	mux.HandleFunc("POST /api/my-automation/{id}/login", s.saveMyAutomationLogin)
	mux.HandleFunc("POST /api/my-automation/{id}/run", s.runMyAutomation)
	mux.HandleFunc("GET /api/automation/options", s.automationOptions)
	mux.HandleFunc("GET /api/automation/credentials", s.listAutomationCredentials)
	mux.HandleFunc("POST /api/automation/credentials", s.saveAutomationCredential)
	mux.HandleFunc("DELETE /api/automation/credentials", s.deleteAutomationCredential)
	mux.HandleFunc("GET /api/automation/storage", s.listAutomationStorage)
	mux.HandleFunc("GET /api/automation/storage/{credentialId}", s.getAutomationStorage)
	mux.HandleFunc("POST /api/automation/storage", s.saveAutomationStorage)
	mux.HandleFunc("GET /api/automation/jobs", s.listAutomationJobs)
	mux.HandleFunc("POST /api/automation/jobs", s.saveAutomationJob)
	mux.HandleFunc("POST /api/automation/jobs/bulk", s.bulkAutomationJobs)
	mux.HandleFunc("POST /api/automation/jobs/{id}/run", s.runAutomationJobNow)
	mux.HandleFunc("POST /api/automation/jobs/unstick", s.unstickAutomationJobs)
	mux.HandleFunc("DELETE /api/automation/jobs", s.deleteAutomationJob)
	mux.HandleFunc("GET /api/automation/logs", s.listAutomationLogs)
	mux.HandleFunc("DELETE /api/automation/logs", s.clearAutomationLogs)

	mux.HandleFunc("GET /api/ahrefs-bar/overview", s.ahrefsBarOverview)
	mux.HandleFunc("GET /api/ahrefs-bar/cache", s.listAhrefsBarFileCache)
	mux.HandleFunc("DELETE /api/ahrefs-bar/cache", s.deleteAhrefsBarFileCache)
	mux.HandleFunc("GET /api/ahrefs-bar/accounts", s.listAhrefsBarAccounts)
	mux.HandleFunc("GET /api/ahrefs-bar/accounts/{id}", s.getAhrefsBarAccount)
	mux.HandleFunc("POST /api/ahrefs-bar/accounts", s.saveAhrefsBarAccount)
	mux.HandleFunc("DELETE /api/ahrefs-bar/accounts", s.deleteAhrefsBarAccount)
	mux.HandleFunc("GET /api/ahrefs-bar/account-links/sources", s.ahrefsBarAccountLinkSources)
	mux.HandleFunc("POST /api/ahrefs-bar/account-links", s.saveAhrefsBarAccountLink)
	mux.HandleFunc("DELETE /api/ahrefs-bar/account-links", s.deleteAhrefsBarAccountLink)
	mux.HandleFunc("GET /api/ahrefs-bar/portals", s.listAhrefsBarPortals)
	mux.HandleFunc("GET /api/ahrefs-bar/portals/{id}", s.getAhrefsBarPortal)
	mux.HandleFunc("POST /api/ahrefs-bar/portals", s.saveAhrefsBarPortal)
	mux.HandleFunc("DELETE /api/ahrefs-bar/portals", s.deleteAhrefsBarPortal)
	mux.HandleFunc("GET /api/ahrefs-bar/settings", s.getAhrefsBarSettings)
	mux.HandleFunc("POST /api/ahrefs-bar/settings", s.saveAhrefsBarSettings)
	mux.HandleFunc("GET /api/ahrefs-bar/costs", s.listAhrefsBarCosts)
	mux.HandleFunc("POST /api/ahrefs-bar/costs", s.saveAhrefsBarCost)
	mux.HandleFunc("GET /api/ahrefs-bar/user-limits", s.listAhrefsBarUserLimits)
	mux.HandleFunc("POST /api/ahrefs-bar/user-limits", s.saveAhrefsBarUserLimit)
	mux.HandleFunc("DELETE /api/ahrefs-bar/user-limits", s.deleteAhrefsBarUserLimit)
	mux.HandleFunc("GET /api/ahrefs-bar/usage", s.listAhrefsBarUsage)
	mux.HandleFunc("GET /api/ahrefs-bar/meters", s.getAhrefsBarMeters)
	mux.HandleFunc("POST /api/ahrefs-bar/meters/reset", s.resetAhrefsBarMetersHandler)
	mux.HandleFunc("GET /api/ahrefs-bar/sessions", s.listAhrefsBarSessions)
	mux.HandleFunc("POST /api/ahrefs-bar/sessions/sticky", s.assignAhrefsBarSessionSticky)
	mux.HandleFunc("GET /api/ahrefs-bar/extension-info", s.ahrefsBarExtInfo)
	mux.HandleFunc("GET /api/ahrefs-bar/extension.zip", s.downloadAhrefsBarExtension)
	mux.HandleFunc("GET /api/ahrefs-bar/tm-check.php", s.downloadAhrefsBarTMCheck)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func (s *server) ok(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.auth(w, r); !ok {
		return
	}
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) emptyList(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.auth(w, r); !ok {
		return
	}
	writeJSON(w, 200, []any{})
}

func (s *server) emptyPage(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.auth(w, r); !ok {
		return
	}
	page, size, _ := pageQuery(r)
	writeJSON(w, 200, map[string]any{"items": []any{}, "total": 0, "page": page, "pageSize": size})
}

func pageQuery(r *http.Request) (int, int, string) {
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	if page < 1 {
		page = 1
	}
	size, _ := strconv.Atoi(r.URL.Query().Get("pageSize"))
	if size < 1 || size > 200 {
		size = 8
	}
	return page, size, strings.TrimSpace(r.URL.Query().Get("query"))
}

func (s *server) auth(w http.ResponseWriter, r *http.Request) (operator, bool) {
	token := ""
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		token = strings.TrimPrefix(header, "Bearer ")
	}
	if token == "" {
		if c, err := r.Cookie("panel_session"); err == nil {
			token = c.Value
		}
	}
	if token == "" {
		writeErr(w, http.StatusUnauthorized, "Sign in required")
		return operator{}, false
	}
	var op operator
	var expires string
	err := s.db.QueryRow(`SELECT o.id, o.username, o.role, o.status, s.expires_at
		FROM admin_sessions s JOIN operators o ON o.id = s.operator_id WHERE s.token = ?`, token).
		Scan(&op.ID, &op.Username, &op.Role, &op.Status, &expires)
	if err != nil || op.Status != "active" || sessionExpired(expires) {
		if err == nil {
			_, _ = s.db.Exec(`DELETE FROM admin_sessions WHERE token = ?`, token)
		}
		writeErr(w, http.StatusUnauthorized, "Sign in required")
		return operator{}, false
	}
	return op, true
}

func sessionExpired(raw string) bool {
	raw = strings.TrimSpace(raw)
	for _, layout := range []string{time.RFC3339, "2006-01-02 15:04:05", "2006-01-02T15:04:05"} {
		exp, err := time.Parse(layout, raw)
		if err == nil {
			return !exp.After(time.Now())
		}
	}
	return true
}

func sessionCookie(r *http.Request, token string, maxAge int) *http.Cookie {
	secure := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	return &http.Cookie{
		Name: "panel_session", Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, Secure: secure, MaxAge: maxAge,
	}
}

func (s *server) masterOnly(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		op, ok := s.auth(w, r)
		if !ok {
			return
		}
		if op.Role != "master" {
			writeErr(w, 403, "Master only")
			return
		}
		next(w, r)
	}
}

var panelLogin = newLoginGate()

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	ip := clientIP(r)
	if !panelLogin.allow(ip) {
		writeErr(w, http.StatusTooManyRequests, "Too many sign-in attempts. Wait a few minutes and try again.")
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, "Invalid body")
		return
	}
	var op operator
	var hash string
	err := s.db.QueryRow(`SELECT id, username, role, status, password_hash FROM operators WHERE username = ?`, strings.TrimSpace(body.Username)).
		Scan(&op.ID, &op.Username, &op.Role, &op.Status, &hash)
	if err != nil || !verifyPassword(hash, body.Password) || op.Status != "active" {
		panelLogin.fail(ip)
		writeErr(w, 401, "Invalid username or password")
		return
	}
	panelLogin.success(ip)
	if !strings.HasPrefix(hash, "$2") {
		if next := hashPassword(body.Password); next != "" {
			_, _ = s.db.Exec(`UPDATE operators SET password_hash=? WHERE id=?`, next, op.ID)
		}
	}
	buf := make([]byte, 32)
	_, _ = rand.Read(buf)
	token := hex.EncodeToString(buf)
	expires := time.Now().Add(7 * 24 * time.Hour).UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`INSERT INTO admin_sessions (token, operator_id, expires_at) VALUES (?,?,?)`, token, op.ID, expires)
	http.SetCookie(w, sessionCookie(r, token, 7*24*3600))
	out := s.operatorJSON(op)
	out["token"] = token
	writeJSON(w, 200, out)
}

func (s *server) operatorJSON(op operator) map[string]any {
	ids := []int{}
	if op.Role == "master" {
		rows, err := s.db.Query(`SELECT id FROM websites ORDER BY id`)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int
				_ = rows.Scan(&id)
				ids = append(ids, id)
			}
		}
	} else {
		rows, err := s.db.Query(`SELECT website_id FROM operator_websites WHERE operator_id = ? ORDER BY website_id`, op.ID)
		if err == nil {
			defer rows.Close()
			for rows.Next() {
				var id int
				_ = rows.Scan(&id)
				ids = append(ids, id)
			}
		}
	}
	return map[string]any{
		"id":                 op.ID,
		"username":           op.Username,
		"role":               op.Role,
		"website_ids":        ids,
		"ahrefs_bar_enabled": s.operatorAhrefsBarEnabled(op),
	}
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	seen := map[string]bool{}
	if c, err := r.Cookie("panel_session"); err == nil && c.Value != "" {
		seen[c.Value] = true
	}
	if header := r.Header.Get("Authorization"); strings.HasPrefix(header, "Bearer ") {
		if token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer ")); token != "" {
			seen[token] = true
		}
	}
	for token := range seen {
		_, _ = s.db.Exec(`DELETE FROM admin_sessions WHERE token = ?`, token)
	}
	http.SetCookie(w, sessionCookie(r, "", -1))
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) me(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	writeJSON(w, 200, s.operatorJSON(op))
}

func (s *server) changePassword(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	var body struct {
		Password string `json:"password"`
	}
	_ = json.NewDecoder(r.Body).Decode(&body)
	if len(body.Password) < 8 {
		writeErr(w, 400, "Use at least 8 characters")
		return
	}
	_, _ = s.db.Exec(`UPDATE operators SET password_hash = ? WHERE id = ?`, hashPassword(body.Password), op.ID)
	writeJSON(w, 200, map[string]string{"status": "ok"})
}

func (s *server) dashboard(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.purgeOldRows()
	now := time.Now().UTC().Format(time.RFC3339)
	accScope, accArgs := s.scope(op, "website_id")
	sessScope, sessArgs := s.scope(op, "website_id")
	useScope, useArgs := s.scope(op, "website_id")
	liveScope, liveArgs := s.scope(op, "s.website_id")
	loginScope, loginArgs := s.scope(op, "website_id")
	var accounts, active, hits int
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM accounts WHERE `+accScope, accArgs...).Scan(&accounts)
	activeArgs := append([]any{now}, sessArgs...)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM live_sessions WHERE expires_at > ? AND `+sessScope, activeArgs...).Scan(&active)
	today := time.Now().UTC().Format("2006-01-02")
	hitArgs := append([]any{today}, useArgs...)
	_ = s.db.QueryRow(`SELECT COUNT(*) FROM usage_events WHERE timestamp >= ? AND `+useScope, hitArgs...).Scan(&hits)
	liveArgs = append([]any{now}, liveArgs...)
	rows, err := s.db.Query(`SELECT s.username, s.website_id, w.name, s.client_ip, s.created_at, s.expires_at,
		COALESCE(NULLIF(TRIM(s.assigned_slot_label),''), NULLIF(a.name,''), 'Auto')
		FROM live_sessions s JOIN websites w ON w.id=s.website_id LEFT JOIN accounts a ON a.id=s.assigned_account_id
		WHERE s.expires_at > ? AND `+liveScope+` ORDER BY s.id DESC LIMIT 8`, liveArgs...)
	users := []any{}
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var websiteID int
			var username, website, ip, created, expires, account string
			if rows.Scan(&username, &websiteID, &website, &ip, &created, &expires, &account) == nil {
				if strings.TrimSpace(account) == "" {
					account = "Auto"
				}
				users = append(users, map[string]any{
					"username": username, "website_id": websiteID, "website_name": website, "client_ip": ip,
					"created_at": created, "expires_at": expires, "assigned_account_name": account,
				})
			}
		}
	}
	chart := []any{}
	for i := 6; i >= 0; i-- {
		day := time.Now().UTC().AddDate(0, 0, -i).Format("2006-01-02")
		next := time.Now().UTC().AddDate(0, 0, -i+1).Format("2006-01-02")
		var n int
		dayArgs := append([]any{day, next}, loginArgs...)
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM login_events WHERE logged_in_at >= ? AND logged_in_at < ? AND `+loginScope, dayArgs...).Scan(&n)
		chart = append(chart, map[string]any{"day": day, "hits": n})
	}
	writeJSON(w, 200, map[string]any{
		"active_sessions": active, "accounts_total": accounts, "credit_hits_today": hits,
		"active_users_list": users, "credit_hits_7d": chart,
		"attention": map[string]any{
			"cookies":  map[string]any{"count": 0, "items": []any{}},
			"limits":   map[string]any{"count": 0, "items": []any{}},
			"expiring": map[string]any{"count": 0, "items": []any{}},
		},
	})
}

func readBody(r *http.Request, v any) error {
	defer r.Body.Close()
	// 16MB: GoAuto dumps with localStorage (e.g. Magnific ai_models) exceed 1MB.
	return json.NewDecoder(io.LimitReader(r.Body, 16<<20)).Decode(v)
}
