package main

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPoolFillsAllAutoLoginSlots(t *testing.T) {
	var mu sync.Mutex
	tried, refused := map[string]int{}, map[string]semrushLoginResult{}
	old := semrushLogin
	semrushLogin = func(email, _, _ string) (semrushLoginResult, error) {
		mu.Lock()
		defer mu.Unlock()
		tried[email]++
		if r, bad := refused[email]; bad {
			return r, fmt.Errorf("%s", r.Message)
		}
		return semrushLoginResult{Cookie: "session=" + email, NextStatus: "active"}, nil
	}
	reset := func() {
		poolReloginAt = map[int]time.Time{}
		poolRetries = map[int]*poolRetryState{}
		poolProxyMu.Lock()
		poolProxyCooldown = map[string]time.Time{}
		poolProxyMu.Unlock()
	}
	t.Cleanup(func() { semrushLogin = old; reset() })
	var s *server
	setup := func(t *testing.T, slots, accounts int) int {
		t.Helper()
		reset()
		s, _ = openAutomationTestDB(t)
		s.db.SetMaxOpenConns(1) // as in db.go
		ensureAccountPoolTable(s.db, false)
		site := myAutomationSite(t, s, "pool", "auto_pool")
		if _, err := s.db.Exec(`INSERT INTO settings ("key", value) VALUES (?,?)`, fmt.Sprintf("smo_auto_slots_%d", site), fmt.Sprint(slots)); err != nil {
			t.Fatal(err)
		}
		for i := 1; i <= accounts; i++ {
			if _, err := s.db.Exec(`INSERT INTO account_pool (website_id, tool_name, email, password, status) VALUES (?,'semrush',?,'x','standby')`, site, fmt.Sprintf("%s-%d", t.Name(), i)); err != nil {
				t.Fatal(err)
			}
		}
		return site
	}
	name := func(t *testing.T, i int) string { return fmt.Sprintf("%s-%d", t.Name(), i) }
	logins := func(email string) int { mu.Lock(); defer mu.Unlock(); return tried[email] }
	wait := func(t *testing.T, what string, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(3 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal(what)
			}
		}
	}

	t.Run("five slots, six accounts", func(t *testing.T) {
		site := setup(t, 5, 6)
		s.autoWakeAccountPool(site)
		if n := s.activePoolCount(site); n != 5 {
			t.Fatalf("%d active, want 5", n)
		}
		wait(t, "the spare was not prepared", func() bool { return logins(name(t, 6)) == 1 })
		for i := 1; i <= 6; i++ {
			if n := logins(name(t, i)); n != 1 {
				t.Fatalf("account %d logged in %d times", i, n)
			}
		}
		if len(s.poolWebsitesBelowLimit()) != 0 {
			t.Fatal("a full website is tried again")
		}
	})
	t.Run("bad accounts are skipped and do not stop the rest", func(t *testing.T) {
		mu.Lock()
		refused[name(t, 1)] = semrushLoginResult{StatusCode: 401, NextStatus: "bad_creds", Message: "Wrong login or password."}
		refused[name(t, 3)] = semrushLoginResult{StatusCode: 403, NextStatus: "disabled", Message: "Your account has been disabled."}
		mu.Unlock()
		site := setup(t, 5, 4)
		s.autoWakeAccountPool(site)
		if n := s.activePoolCount(site); n != 2 {
			t.Fatalf("%d active, want the 2 good ones", n)
		}
	})
	t.Run("captcha stops further logins, the retry continues later", func(t *testing.T) {
		mu.Lock()
		refused[name(t, 2)] = semrushLoginResult{StatusCode: 400, NextStatus: "cooldown", Message: "recaptcha needed"}
		mu.Unlock()
		site := setup(t, 3, 3)
		s.autoWakeAccountPool(site)
		if s.activePoolCount(site) != 1 || logins(name(t, 3)) != 0 {
			t.Fatalf("active=%d, third account tried %d times", s.activePoolCount(site), logins(name(t, 3)))
		}
		mu.Lock()
		delete(refused, name(t, 2))
		mu.Unlock()
		poolProxyMu.Lock()
		poolProxyCooldown = map[string]time.Time{}
		poolProxyMu.Unlock()
		if got := s.poolWebsitesBelowLimit(); len(got) != 1 {
			t.Fatalf("below limit: %v", got)
		}
		s.retryAccountPool(site)
		if n := s.activePoolCount(site); n != 3 {
			t.Fatalf("%d active after the retry", n)
		}
	})
	t.Run("a lost account is replaced, the others stay", func(t *testing.T) {
		site := setup(t, 2, 3)
		s.autoWakeAccountPool(site)
		wait(t, "the spare was not prepared", func() bool {
			var n int
			_ = s.db.QueryRow(`SELECT COUNT(*) FROM account_pool WHERE status='standby' AND LENGTH(cookie)>0`).Scan(&n)
			return n == 1
		})
		var id int
		_ = s.db.QueryRow(`SELECT id FROM account_pool WHERE email=?`, name(t, 1)).Scan(&id)
		got, _, err := s.activateNextSemrushPool(site, id, "disabled", "test")
		if err != nil || got.Email != name(t, 2) {
			t.Fatalf("%+v %v", got, err)
		}
		wait(t, "the slot stayed empty", func() bool { return s.activePoolCount(site) == 2 })
		var active []string
		rows, _ := s.db.Query(`SELECT email FROM account_pool WHERE status='active' ORDER BY id`)
		for rows.Next() {
			var e string
			_ = rows.Scan(&e)
			active = append(active, e)
		}
		rows.Close()
		if strings.Join(active, " ") != name(t, 2)+" "+name(t, 3) {
			t.Fatalf("active: %v", active)
		}
	})
	t.Run("one slot keeps one account", func(t *testing.T) {
		site := setup(t, 1, 3)
		s.autoWakeAccountPool(site)
		if n := s.activePoolCount(site); n != 1 {
			t.Fatalf("%d active, want 1", n)
		}
		// Also lets the background login end before the next test.
		wait(t, "the spare was not prepared", func() bool { return logins(name(t, 2)) == 1 })
	})
}
