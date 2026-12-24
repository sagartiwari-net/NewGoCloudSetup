package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"panel-api/automation"
)

// renewingSite accepts one session and gives a new cookie on every visit, like Sell The Trend.
type renewingSite struct {
	visits  int
	live    string
	agents  []string
	proxies []string
	during  func()
}

func (r *renewingSite) PortalHost() string { return "www.sellthetrend.com" }

func (r *renewingSite) Check(ctx context.Context, cookies []cookieJSON) (bool, []cookieJSON, error) {
	r.visits++
	r.agents = append(r.agents, automation.UserAgent(ctx))
	r.proxies = append(r.proxies, proxyText(automation.Proxy(ctx)))
	if r.during != nil {
		r.during()
	}
	if len(cookies) != 1 || cookies[0].Value != r.live {
		return false, nil, nil
	}
	r.live = fmt.Sprintf("renewed-%d", r.visits)
	return true, []cookieJSON{{Name: "sell_the_trend_session", Value: r.live, Domain: "www.sellthetrend.com", Path: "/"}}, nil
}

func (r *renewingSite) Login(context.Context, string, string) ([]cookieJSON, error) {
	return nil, &automation.PageError{Kind: errors.New("signed out")}
}

func (r *renewingSite) Capture(_ context.Context, portal []cookieJSON, _ string) ([]cookieJSON, error) {
	return portal, nil
}

func TestCookieOnlyJob(t *testing.T) {
	s, mux := openAutomationTestDB(t)
	site := &renewingSite{live: "pasted"}
	recipeMu.Lock()
	previous := automationRecipes["sellthetrend"]
	automationRecipes["sellthetrend"] = site
	recipeMu.Unlock()
	t.Cleanup(func() { recipeMu.Lock(); automationRecipes["sellthetrend"] = previous; recipeMu.Unlock() })

	exec := func(q string, args ...any) int {
		t.Helper()
		res, err := s.db.Exec(q, args...)
		if err != nil {
			t.Fatal(q, err)
		}
		id, _ := res.LastInsertId()
		return int(id)
	}
	text := func(q string, args ...any) (out string) {
		t.Helper()
		if err := s.db.QueryRow(q, args...).Scan(&out); err != nil {
			t.Fatal(q, err)
		}
		return out
	}
	paste := func(value string) string {
		return `[{"name":"sell_the_trend_session","value":"` + value + `","domain":"www.sellthetrend.com","path":"/"}]`
	}
	website := exec(`INSERT INTO websites (tool_id, name, domain, secret_key) VALUES (1, 'STT', 'stt.test', 'x')`)
	account := exec(`INSERT INTO accounts (website_id, name, cookie, user_agent, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
		VALUES (?, 'main', ?, '', '10.0.0.1:1080:bob:secretpw', 'active', 1, '', '', '', '', '')`, website, paste("pasted"))
	body := fmt.Sprintf(`{"name":"STT","provider":"sellthetrend","credential_id":0,"target_website_id":%d,"target_account_id":%d,"interval_minutes":10,"enabled":true,"job_kind":"tool"}`, website, account)
	save := func() (int, string) {
		rec := callAuth(t, mux, http.MethodPost, "/api/automation/jobs", body, "recloud-test")
		return rec.Code, rec.Body.String()
	}
	if code, out := save(); code != 200 {
		t.Fatalf("job without a login was refused: %d %s", code, out)
	}
	if code, out := save(); code != 400 || !strings.Contains(out, "already has a job") {
		t.Fatalf("second job on one account: %d %s", code, out)
	}
	var job, credential int
	if err := s.db.QueryRow(`SELECT id, credential_id FROM automation_jobs WHERE provider='sellthetrend'`).Scan(&job, &credential); err != nil || credential <= 0 {
		t.Fatal(err, credential)
	}
	due := func() {
		exec(`UPDATE automation_jobs SET next_run_at='2000-01-01T00:00:00Z' WHERE id=?`, job)
		s.runDueAutomationJobs()
		if text(`SELECT running FROM automation_jobs WHERE id=?`, job) != "0" {
			t.Fatal("job is stuck")
		}
	}
	cookie := func() string { return text(`SELECT cookie FROM accounts WHERE id=?`, account) }
	result := func() string {
		return text(`SELECT last_result FROM automation_jobs WHERE id=?`, job) + ": " + text(`SELECT last_reason FROM automation_jobs WHERE id=?`, job)
	}

	due()
	if site.visits != 0 || !strings.HasPrefix(result(), "failed") {
		t.Fatalf("no user agent must not visit the site: %d %s", site.visits, result())
	}
	exec(`UPDATE accounts SET user_agent='Browser A' WHERE id=?`, account)
	due()
	exec(`UPDATE accounts SET user_agent='Browser B' WHERE id=?`, account)
	due()
	if got := strings.Join(site.agents, ","); got != "Browser A,Browser B" {
		t.Fatalf("user agent was not read fresh: %s", got)
	}
	if site.proxies[0] != "socks5://bob:secretpw@10.0.0.1:1080" {
		t.Fatalf("proxy %s", site.proxies[0])
	}
	if !strings.Contains(cookie(), "renewed-2") || !strings.HasPrefix(result(), "ok") {
		t.Fatalf("renewed cookie not saved: %s", result())
	}

	// A cookie pasted while a run is under way wins.
	site.during = func() { exec(`UPDATE accounts SET cookie=? WHERE id=?`, paste("mine"), account) }
	due()
	site.during = nil
	if !strings.Contains(cookie(), "mine") {
		t.Fatal("a pasted cookie was overwritten")
	}

	// Signed out: asked once, then quiet until something changes or somebody presses Run now.
	visits := site.visits
	due()
	due()
	due()
	if site.visits != visits+1 || !strings.Contains(cookie(), "mine") || !strings.HasPrefix(result(), "failed") {
		t.Fatalf("visits=%d want %d, %s", site.visits, visits+1, result())
	}
	exec(`UPDATE automation_jobs SET run_requested=1 WHERE id=?`, job)
	s.runDueAutomationJobs()
	if site.visits != visits+2 {
		t.Fatal("Run now did not ask again")
	}
	site.live = "new"
	exec(`UPDATE accounts SET cookie=? WHERE id=?`, paste("new"), account)
	due()
	if !strings.Contains(cookie(), "renewed-") || !strings.HasPrefix(result(), "ok") {
		t.Fatalf("a new cookie did not start it again: %s", result())
	}

	visits = site.visits
	exec(`UPDATE accounts SET proxy='ftp://nope' WHERE id=?`, account)
	due()
	if site.visits != visits || !strings.Contains(result(), "proxy") {
		t.Fatalf("an unusable proxy must not be skipped: %s", result())
	}
	if n := text(`SELECT COUNT(*) FROM automation_logs WHERE message LIKE '%secretpw%' OR message LIKE '%renewed-%'`); n != "0" {
		t.Fatal("a secret reached the log")
	}

	// A job without a named account follows the cookie saved last, also after accounts are replaced.
	exec(`UPDATE automation_jobs SET enabled=0 WHERE id=?`, job)
	body = fmt.Sprintf(`{"name":"Auto","provider":"sellthetrend","target_website_id":%d,"interval_minutes":10,"enabled":true,"job_kind":"tool"}`, website)
	if code, out := save(); code != 200 {
		t.Fatalf("automatic job: %d %s", code, out)
	}
	if code, _ := save(); code != 400 {
		t.Fatal("two automatic jobs on one website")
	}
	named := job
	job, _ = strconv.Atoi(text(`SELECT id FROM automation_jobs WHERE name='Auto'`))
	exec(`DELETE FROM accounts`)
	due()
	if !strings.Contains(result(), "Mapped Accounts") {
		t.Fatalf("no account yet: %s", result())
	}
	add := func(name, value, status, saved string) int {
		return exec(`INSERT INTO accounts (website_id, name, cookie, user_agent, proxy, status, show_limit, description, automation_task_uid, automation_ingest_key, cookie_updated_at, last_used_at)
			VALUES (?, ?, ?, 'Browser C', '', ?, 1, '', '', '', ?, '')`, website, name, paste(value), status, saved)
	}
	add("old", "older", "active", "2026-01-01T00:00:00Z")
	account = add("latest", "chosen", "logged_out", "2026-01-02T00:00:00Z")
	add("off", "off", "inactive", "2026-01-03T00:00:00Z")
	site.live = "chosen"
	due()
	if !strings.Contains(cookie(), "renewed-") || text(`SELECT status FROM accounts WHERE id=?`, account) != "active" {
		t.Fatalf("latest account was not used: %s", result())
	}
	job = named

	if rec := callAuth(t, mux, http.MethodDelete, fmt.Sprintf("/api/automation/jobs?id=%d", job), "", "recloud-test"); rec.Code != 200 {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body.String())
	}
	if text(`SELECT COUNT(*) FROM automation_credentials WHERE id=?`, credential) != "0" || text(`SELECT COUNT(*) FROM automation_storage WHERE credential_id=?`, credential) != "0" {
		t.Fatal("the job's own credential was left behind")
	}
}
