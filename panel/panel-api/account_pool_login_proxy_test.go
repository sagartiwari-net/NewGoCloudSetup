package main

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// The proxy of an Auto-Pool account is for logging in. Its cookie is used without it.
func TestPoolProxyIsOnlyForLogin(t *testing.T) {
	const proxy = "socks5://user:pass@198.51.100.7:1080"
	old := semrushLogin
	used := make(chan string, 10)
	semrushLogin = func(email, _, p string) (semrushLoginResult, error) {
		used <- p
		return semrushLoginResult{Cookie: "session=" + email, NextStatus: "active"}, nil
	}
	reset := func() {
		poolRetries = map[int]*poolRetryState{}
		poolProxyMu.Lock()
		poolProxyCooldown = map[string]time.Time{}
		poolProxyMu.Unlock()
	}
	reset()
	t.Cleanup(func() { semrushLogin = old; reset() })

	s, _ := openAutomationTestDB(t)
	s.db.SetMaxOpenConns(1) // as in db.go
	ensureAccountPoolTable(s.db, false)
	ensureSemrushOfficialPoolTable(s.db, false)
	site := myAutomationSite(t, s, "pool", "auto_pool")
	if _, err := s.db.Exec(`INSERT INTO account_pool (website_id, tool_name, email, password, proxy, status) VALUES (?,'semrush','one@example.test','x',?,'standby')`, site, proxy); err != nil {
		t.Fatal(err)
	}
	// A row left by the old version, with the login proxy copied into it.
	if _, err := s.db.Exec(`INSERT INTO accounts (website_id, name, cookie, user_agent, proxy, proxy_id, status, description) VALUES (?,'mirror','old','ua',?,5,'active','Active: old')`, site, proxy); err != nil {
		t.Fatal(err)
	}

	acc, _, err := s.activateNextSemrushPool(site, 0, "", "test")
	if err != nil {
		t.Fatal(err)
	}
	if got := <-used; got != proxy {
		t.Fatalf("login went through %q, want the chosen proxy", got)
	}
	if acc.Cookie == "" || acc.Proxy != "" {
		t.Fatalf("activated account: %+v", acc)
	}

	var saved, mirrored string
	var mirroredID int
	_ = s.db.QueryRow(`SELECT proxy FROM account_pool WHERE website_id=?`, site).Scan(&saved)
	_ = s.db.QueryRow(`SELECT proxy, COALESCE(proxy_id,0) FROM accounts WHERE website_id=?`, site).Scan(&mirrored, &mirroredID)
	if saved != proxy {
		t.Fatalf("the login proxy was lost: %q", saved)
	}
	if mirrored != "" || mirroredID != 0 {
		t.Fatalf("the login proxy was saved with the cookie: %q %d", mirrored, mirroredID)
	}

	w := httptest.NewRecorder()
	s.internalSemrushOfficialSlots(w, httptest.NewRequest("GET", fmt.Sprintf("/?website_id=%d", site), nil))
	var out struct {
		Slots []struct{ Cookie, Proxy string }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil || len(out.Slots) != 1 || out.Slots[0].Cookie == "" || out.Slots[0].Proxy != "" {
		t.Fatalf("slots: %v %+v", err, out)
	}
	w = httptest.NewRecorder()
	s.internalPoolActive(w, httptest.NewRequest("GET", fmt.Sprintf("/?website_id=%d", site), nil))
	if w.Code != 200 || strings.Contains(w.Body.String(), "198.51.100.7") {
		t.Fatalf("pool/active: %d %s", w.Code, w.Body.String())
	}
}
