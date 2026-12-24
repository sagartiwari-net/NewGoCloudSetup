package main

import (
	"fmt"
	"testing"
	"time"
)

func TestPoolRetryDelay(t *testing.T) {
	for fails, want := range map[int]int{1: 5, 2: 10, 3: 20, 4: 40, 5: 60, 50: 60} {
		if got := poolRetryDelay(fails); got != time.Duration(want)*time.Minute {
			t.Errorf("after %d failures: %s, want %d min", fails, got, want)
		}
	}
}

func TestPoolRetry(t *testing.T) {
	s, _ := openAutomationTestDB(t)
	s.db.SetMaxOpenConns(1) // as in db.go: the alert goroutine would lock SQLite otherwise
	ensureAccountPoolTable(s.db, false)
	tried := []string{}
	works := false
	old := semrushLogin
	semrushLogin = func(email, _, _ string) (semrushLoginResult, error) {
		tried = append(tried, email)
		if works {
			return semrushLoginResult{Cookie: "session=fresh-cookie", NextStatus: "active"}, nil
		}
		return semrushLoginResult{StatusCode: 403, NextStatus: "cooldown", Message: "try later"}, fmt.Errorf("try later")
	}
	t.Cleanup(func() { semrushLogin = old; poolRetries = map[int]*poolRetryState{} })
	add := func(site int, email, status, cookie, until string) {
		t.Helper()
		if _, err := s.db.Exec(`INSERT INTO account_pool (website_id, tool_name, email, password, status, cookie, cooldown_until) VALUES (?,'semrush',?,'x',?,?,?)`,
			site, email, status, cookie, until); err != nil {
			t.Fatal(err)
		}
	}
	past, future := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339), time.Now().UTC().Add(time.Hour).Format(time.RFC3339)
	status := func(email string) (st string) {
		_ = s.db.QueryRow(`SELECT status FROM account_pool WHERE email=?`, email).Scan(&st)
		return
	}
	tick := func() {
		for _, wid := range s.poolWebsitesWithoutActive() {
			s.retryAccountPool(wid)
		}
	}
	site := func(name string) int { return myAutomationSite(t, s, name, "auto_pool") }

	busy, dead, waiting, down := site("busy"), site("dead"), site("waiting"), site("down")
	add(busy, "busy-active", "active", "session=1", "")
	add(busy, "busy-spare", "standby", "", "")
	add(dead, "dead-off", "disabled", "", "")
	add(dead, "dead-pass", "bad_creds", "", past)
	add(waiting, "waiting-1", "cooldown", "", future)
	add(down, "down-1", "cooldown", "", past)
	tick()
	if fmt.Sprint(tried) != "[down-1]" {
		t.Fatalf("tried %v, want only down-1", tried)
	}
	if st := poolRetries[down]; st.fails != 1 || time.Until(st.next) < 4*time.Minute {
		t.Fatalf("no wait after a failure: %+v", st)
	}
	// Not before the wait is over, also when the account itself is ready.
	_, _ = s.db.Exec(`UPDATE account_pool SET cooldown_until=? WHERE email='down-1'`, past)
	tick()
	if len(tried) != 1 {
		t.Fatalf("tried again too early: %v", tried)
	}
	// The first failure is announced, the same one again is not.
	if poolRetryQuiet(down) {
		t.Fatal("the first failure was kept quiet")
	}
	poolRetries[down].next = time.Time{}
	tick()
	if len(tried) != 2 || !poolRetryQuiet(down) || poolRetries[down].fails != 2 {
		t.Fatalf("second try: %v %+v", tried, poolRetries[down])
	}
	_, _ = s.db.Exec(`UPDATE account_pool SET cooldown_until=? WHERE email='down-1'`, past)
	works = true
	resetPoolRetry(down)
	tick()
	if status("down-1") != "active" || status("dead-off") != "disabled" || status("dead-pass") != "bad_creds" || status("busy-spare") != "standby" {
		t.Fatalf("after retry: %s %s %s %s", status("down-1"), status("dead-off"), status("dead-pass"), status("busy-spare"))
	}
	tick()
	if poolRetries[down] != nil {
		t.Fatal("a website that works again keeps its failures")
	}
}

func TestPoolRetryLeavesRestingProxyAlone(t *testing.T) {
	s, _ := openAutomationTestDB(t)
	s.db.SetMaxOpenConns(1) // as in db.go: the alert goroutine would lock SQLite otherwise
	ensureAccountPoolTable(s.db, false)
	calls := 0
	old := semrushLogin
	semrushLogin = func(_, _, _ string) (semrushLoginResult, error) {
		calls++
		return semrushLoginResult{StatusCode: 400, NextStatus: "cooldown", Message: "recaptcha needed"}, fmt.Errorf("recaptcha needed")
	}
	t.Cleanup(func() {
		semrushLogin = old
		poolRetries = map[int]*poolRetryState{}
		poolProxyMu.Lock()
		poolProxyCooldown = map[string]time.Time{}
		poolProxyMu.Unlock()
	})
	site := myAutomationSite(t, s, "captcha", "auto_pool")
	if _, err := s.db.Exec(`INSERT INTO account_pool (website_id, tool_name, email, password, status) VALUES (?,'semrush','c','x','standby')`, site); err != nil {
		t.Fatal(err)
	}
	s.retryAccountPool(site)
	var st, msg string
	_ = s.db.QueryRow(`SELECT status, last_error FROM account_pool`).Scan(&st, &msg)
	if calls != 1 || st != "standby" || msg == "" {
		t.Fatalf("calls=%d status=%q last_error=%q", calls, st, msg)
	}
	resetPoolRetry(site)
	s.retryAccountPool(site)
	if calls != 1 || poolRetries[site].fails != 0 {
		t.Fatalf("a resting proxy was used: calls=%d state=%+v", calls, poolRetries[site])
	}
}
