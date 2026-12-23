package main

import (
	"context"
	"testing"
	"time"

	"panel-api/automation"
)

func TestLogoutDetectUsesAccountCookie(t *testing.T) {
	s, _ := openAutomationTestDB(t)
	session := func(value string) string {
		return `[{"name":"__Secure-next-auth.session-token","value":"` + value + `","domain":".chatgpt.com","path":"/"}]`
	}
	exec := func(query string, args ...any) int {
		t.Helper()
		res, err := s.db.Exec(query, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return int(id)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = s.db.Exec(`UPDATE automation_jobs SET enabled=0`)
	cred := exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at) VALUES ('c','chatgpt','a@example.com','',?,?)`, now, now)
	site := insertMarkhorWebsite(t, s, "Test ChatGPT", "cgpt.example")
	account := exec(`INSERT INTO accounts (website_id, name, cookie, status) VALUES (?,?,?,'active')`, site, "one", session("dead"))
	job := insertAutomationJob(t, s, "ChatGPT", cred, site, 0)
	exec(`UPDATE automation_jobs SET provider='chatgpt', enabled=1, target_account_id=? WHERE id=?`, account, job)
	if err := s.replaceAutomationStorage(cred, session("live")); err != nil {
		t.Fatal(err)
	}

	reason := "logged_out"
	old := logoutProbe
	t.Cleanup(func() { logoutProbe = old })
	logoutProbe = func(_ context.Context, cookies []automation.Cookie) (bool, string) {
		for _, cookie := range cookies {
			if cookie.Value == "dead" {
				return false, reason
			}
		}
		return true, "ok"
	}
	queued := func() string {
		t.Helper()
		var cause string
		if err := s.db.QueryRow(`SELECT queued_cause FROM automation_jobs WHERE id=?`, job).Scan(&cause); err != nil {
			t.Fatal(err)
		}
		return cause
	}

	reason = "dial:timeout"
	s.checkChatGPTLogouts()
	if queued() != "" {
		t.Fatal("a network error started a login")
	}
	reason = "logged_out"
	exec(`UPDATE automation_jobs SET last_result='failed', last_run_at=? WHERE id=?`, now, job)
	s.checkChatGPTLogouts()
	if queued() != "" {
		t.Fatal("a job that just failed was retried at once")
	}
	exec(`UPDATE automation_jobs SET last_result='ok' WHERE id=?`, job)
	s.checkChatGPTLogouts()
	if queued() != "trigger" {
		t.Fatal("dead account cookie was not detected while storage was live")
	}
	exec(`UPDATE automation_jobs SET queued_cause='' WHERE id=?`, job)
	exec(`UPDATE accounts SET cookie=? WHERE id=?`, session("live"), account)
	s.checkChatGPTLogouts()
	if queued() != "" {
		t.Fatal("a live account was treated as logged out")
	}
}
