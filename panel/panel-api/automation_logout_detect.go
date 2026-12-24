package main

import (
	"context"
	"log"
	"strings"
	"time"

	"panel-api/automation"
	"panel-api/automation/chatgpt"
)

const logoutCheckInterval = 2 * time.Minute

// logoutProbe is swapped in tests.
var logoutProbe = chatgpt.ProbeSession

func (s *server) pollLogoutDetection() {
	time.Sleep(10 * time.Second)
	for {
		s.checkChatGPTLogouts()
		time.Sleep(logoutCheckInterval)
	}
}

type logoutProbeResult struct {
	ok     bool
	reason string
}

// logoutReasonIsReal keeps network errors and WAF pages from starting a login.
func logoutReasonIsReal(reason string) bool {
	return strings.HasPrefix(reason, "logged_out") || reason == "email_mismatch"
}

func (s *server) checkChatGPTLogouts() {
	rows, err := s.db.Query(`SELECT j.id, j.credential_id, j.target_website_id, j.target_account_id, COALESCE(j.job_kind, 'tool'), COALESCE(c.username, '')
		FROM automation_jobs j JOIN automation_credentials c ON c.id = j.credential_id
		WHERE c.provider = 'chatgpt' AND j.enabled = 1 ORDER BY j.id`)
	if err != nil {
		return
	}
	type target struct {
		job, cred, website, account int
		kind, username              string
	}
	var targets []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.job, &t.cred, &t.website, &t.account, &t.kind, &t.username) == nil {
			targets = append(targets, t)
		}
	}
	rows.Close()

	probed := map[string]logoutProbeResult{}
	for _, t := range targets {
		// Skip while any job on this login is running or waiting.
		var busy int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM automation_jobs WHERE credential_id=? AND enabled=1 AND (running=1 OR queued_cause<>'' OR run_requested=1)`, t.cred).Scan(&busy)
		if busy > 0 {
			continue
		}
		cookies := s.readAutomationCookies(t.cred)
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		key := ""
		if t.kind != "session" {
			if t.account <= 0 {
				t.account = s.firstAutomationAccount(t.website)
			}
			// The customer uses the account cookie, so it decides. Storage is only the fallback.
			if live := s.readAccountCookies(t.account); cookieHasChatGPTSession(live) {
				cookies = live
				ctx = automation.WithUserAgent(ctx, s.readAccountUserAgent(t.account))
				key = "account:"
			}
		}
		if !cookieHasChatGPTSession(cookies) {
			cancel()
			continue
		}
		if key == "" {
			// A cookie pasted by hand into an account may belong to another email. Only Storage is pinned.
			ctx = chatgpt.WithLoginEmail(ctx, t.username)
			key = "storage:"
		}
		key += chatGPTSessionKey(cookies)
		result, done := probed[key]
		if !done {
			result.ok, result.reason = logoutProbe(ctx, cookies)
			probed[key] = result
		}
		cancel()
		if result.ok {
			if strings.HasPrefix(key, "account:") && result.reason == "ok" {
				s.noteAccountSignedIn(t.account)
			}
			continue
		}
		if !logoutReasonIsReal(result.reason) {
			log.Printf("[logout-detect] chatgpt job %d probe inconclusive, not treated as logout", t.job)
			continue
		}
		outcome := s.enqueueAutomationTrigger(t.job, t.website)
		log.Printf("[logout-detect] chatgpt job %d account %d logged out (%s) trigger=%s", t.job, t.account, result.reason, outcome)
	}
}

func chatGPTSessionKey(cookies []cookieJSON) string {
	var b strings.Builder
	for _, cookie := range cookies {
		if strings.HasPrefix(strings.TrimSpace(cookie.Name), "__Secure-next-auth.session-token") {
			b.WriteString(cookie.Name + "=" + cookie.Value + ";")
		}
	}
	return b.String()
}
