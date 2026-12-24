package main

import (
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestPoolReloginAfterLogout(t *testing.T) {
	var s *server
	// Counted per e-mail: a login that prepares the next account runs in the
	// background and may end during the following case.
	var mu sync.Mutex
	tried, answer := map[string]int{}, map[string]semrushLoginResult{}
	logins := func(email string) int { mu.Lock(); defer mu.Unlock(); return tried[email] }
	refuse := func(email string, r semrushLoginResult) { mu.Lock(); defer mu.Unlock(); answer[email] = r }
	old := semrushLogin
	semrushLogin = func(email, _, _ string) (semrushLoginResult, error) {
		mu.Lock()
		defer mu.Unlock()
		tried[email]++
		if r, bad := answer[email]; bad {
			return r, fmt.Errorf("%s", r.Message)
		}
		return semrushLoginResult{Cookie: "session=new-" + email, NextStatus: "active"}, nil
	}
	reset := func() {
		poolReloginAt = map[int]time.Time{}
		poolProxyMu.Lock()
		poolProxyCooldown = map[string]time.Time{}
		poolProxyMu.Unlock()
	}
	t.Cleanup(func() { semrushLogin = old; reset() })
	longAgo := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	type acc struct{ email, status, cookie string }
	setup := func(t *testing.T, accs ...acc) (int, map[string]int) {
		t.Helper()
		reset()
		s, _ = openAutomationTestDB(t)
		s.db.SetMaxOpenConns(1) // as in db.go
		ensureAccountPoolTable(s.db, false)
		site, ids := myAutomationSite(t, s, "pool", "auto_pool"), map[string]int{}
		for _, a := range accs {
			res, err := s.db.Exec(`INSERT INTO account_pool (website_id, tool_name, email, password, status, cookie, cookie_updated_at) VALUES (?,'semrush',?,'x',?,?,?)`,
				site, a.email, a.status, a.cookie, longAgo)
			if err != nil {
				t.Fatal(err)
			}
			id, _ := res.LastInsertId()
			ids[a.email] = int(id)
		}
		return site, ids
	}
	row := func(email string) (status, cookie, msg string) {
		_ = s.db.QueryRow(`SELECT status, cookie, last_error FROM account_pool WHERE email=?`, email).Scan(&status, &cookie, &msg)
		return
	}
	out := func(site, id int) (poolActiveAccount, error) {
		a, _, err := s.activateNextSemrushPool(site, id, poolLoggedOut, "redirect_login")
		return a, err
	}

	t.Run("same account logs in again, once", func(t *testing.T) {
		site, ids := setup(t, acc{"one", "active", "session=old"})
		if got, err := out(site, ids["one"]); err != nil || got.Cookie != "session=new-one" || logins("one") != 1 {
			t.Fatalf("%+v %v tried=%v", got, err, logins("one"))
		}
		// A late report about the old session changes nothing.
		if got, err := out(site, ids["one"]); err != nil || got.ID != ids["one"] || logins("one") != 1 {
			t.Fatalf("late report: %+v %v tried=%v", got, err, logins("one"))
		}
		// Logged out again within the hour: it waits instead of logging in.
		_, _ = s.db.Exec(`UPDATE account_pool SET cookie_updated_at=?`, longAgo)
		_, err := out(site, ids["one"])
		if st, cookie, _ := row("one"); err == nil || st != "cooldown" || cookie != "" || logins("one") != 1 {
			t.Fatalf("second logout: %v status=%s cookie=%q tried=%v", err, st, cookie, logins("one"))
		}
	})
	t.Run("semrush refuses", func(t *testing.T) {
		site, ids := setup(t, acc{"two", "active", "session=old"}, acc{"b", "standby", ""})
		refuse("two", semrushLoginResult{StatusCode: 403, NextStatus: "disabled", Message: "account has been disabled"})
		got, err := out(site, ids["two"])
		if st, _, _ := row("two"); err != nil || got.Email != "b" || st != "disabled" {
			t.Fatalf("%+v %v a=%s", got, err, st)
		}
	})
	t.Run("captcha does not hold back a ready account", func(t *testing.T) {
		site, ids := setup(t, acc{"three", "active", "session=old"}, acc{"cold", "standby", ""}, acc{"ready", "standby", "session=ready"})
		refuse("three", semrushLoginResult{StatusCode: 400, NextStatus: "cooldown", Message: "recaptcha needed"})
		got, err := out(site, ids["three"])
		st, _, msg := row("three")
		if err != nil || got.Email != "ready" || st != "standby" || !strings.Contains(msg, "captcha") {
			t.Fatalf("%+v %v a=%s %q", got, err, st, msg)
		}
	})
	t.Run("a blocked account stays blocked", func(t *testing.T) {
		site, ids := setup(t, acc{"four", "disabled", ""}, acc{"b", "active", "session=b"})
		got, _ := out(site, ids["four"])
		if st, _, _ := row("four"); got.Email != "b" || st != "disabled" || logins("four") != 0 {
			t.Fatalf("%+v a=%s tried=%v", got, st, logins("four"))
		}
	})
}
