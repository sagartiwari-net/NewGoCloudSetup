package main

import (
	"context"
	"log"
	"panel-api/automation"
	"panel-api/automation/chatgpt"
	"strings"
	"time"
)

const logoutCheckInterval = 2 * time.Minute

func (s *server) pollLogoutDetection() {
	time.Sleep(10 * time.Second)
	for {
		s.checkChatGPTLogouts()
		time.Sleep(logoutCheckInterval)
	}
}

func (s *server) checkChatGPTLogouts() {
	rows, err := s.db.Query(`SELECT DISTINCT c.id, c.username
		FROM automation_credentials c
		JOIN automation_jobs j ON j.credential_id = c.id
		WHERE c.provider = 'chatgpt' AND j.enabled = 1
		ORDER BY c.id`)
	if err != nil {
		return
	}
	type cred struct {
		id       int
		username string
	}
	var creds []cred
	for rows.Next() {
		var c cred
		if rows.Scan(&c.id, &c.username) == nil {
			creds = append(creds, c)
		}
	}
	rows.Close()

	for _, c := range creds {
		stored := s.readAutomationCookies(c.id)
		if len(stored) == 0 {
			continue
		}
		if !cookieHasChatGPTSession(stored) {
			continue
		}
		// Skip if any job on this credential is already running or queued.
		var busy int
		_ = s.db.QueryRow(`SELECT COUNT(*) FROM automation_jobs WHERE credential_id=? AND enabled=1 AND (running=1 OR queued_cause<>'' OR run_requested=1)`, c.id).Scan(&busy)
		if busy > 0 {
			continue
		}

		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		ctx = chatgpt.WithLoginEmail(ctx, strings.TrimSpace(strings.ToLower(c.username)))
		ok, reason := chatgpt.ProbeSession(ctx, toCookieSlice(stored))
		cancel()

		if ok {
			continue
		}

		log.Printf("[logout-detect] chatgpt credential %d (%s) logged out: %s", c.id, c.username, reason)
		s.triggerJobsForCredential(c.id, "logout:"+reason)
	}
}

func toCookieSlice(cookies []cookieJSON) []automation.Cookie {
	return cookies
}

func (s *server) triggerJobsForCredential(credentialID int, cause string) {
	rows, err := s.db.Query(`SELECT id, target_website_id FROM automation_jobs WHERE credential_id=? AND enabled=1 ORDER BY CASE WHEN job_kind='session' THEN 0 ELSE 1 END, id`, credentialID)
	if err != nil {
		return
	}
	type jobTarget struct {
		id        int
		websiteID int
	}
	var jobs []jobTarget
	for rows.Next() {
		var j jobTarget
		if rows.Scan(&j.id, &j.websiteID) == nil {
			jobs = append(jobs, j)
		}
	}
	rows.Close()

	triggered := 0
	for _, j := range jobs {
		result := s.enqueueAutomationTrigger(j.id, j.websiteID)
		if result == "accepted" || result == "queued" {
			triggered++
		}
	}
	if triggered > 0 {
		log.Printf("[logout-detect] triggered %d job(s) for credential %d", triggered, credentialID)
	}
}
