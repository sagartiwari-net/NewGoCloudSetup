package main

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func usageBody(now time.Time, five, week int, more string) string {
	return fmt.Sprintf(`{"plan_type":"team","rate_limit":{"allowed":%t,"limit_reached":%t,"primary_window":{"used_percent":%d,"limit_window_seconds":18000,"reset_at":%d},"secondary_window":{"used_percent":%d,"limit_window_seconds":604800,"reset_at":%d}}%s}`,
		five < 100 && week < 100, five >= 100 || week >= 100, five, now.Add(2*time.Hour).Unix(), week, now.Add(72*time.Hour).Unix(), more)
}

func TestUsageSpent(t *testing.T) {
	now := time.Unix(1800000000, 0)
	for name, c := range map[string]struct {
		body         string
		spent, known bool
		rest         time.Duration
	}{
		"5 hour full":         {usageBody(now, 100, 95, ""), true, true, 2 * time.Hour},
		"week full":           {usageBody(now, 10, 100, ""), true, true, limitRestMax},
		"almost full":         {usageBody(now, 99, 95, ""), false, true, 0},
		"has credits":         {usageBody(now, 100, 95, `,"credits":{"has_credits":true,"balance":"5"}`), false, true, 0},
		"no credits":          {usageBody(now, 100, 95, `,"credits":{"has_credits":false,"unlimited":false,"balance":"0"}`), true, true, 2 * time.Hour},
		"only a week":         {`{"rate_limit":{"primary_window":null,"secondary_window":{"used_percent":100,"reset_after_seconds":3600}}}`, true, true, time.Hour},
		"another shape":       {`{"usage":[{"used":5}]}`, false, false, 0},
		"not json":            {`<html>`, false, false, 0},
		"allowed, no windows": {`{"allowed":false}`, false, false, 0},
	} {
		rest, spent, known := usageSpent([]byte(c.body), now)
		if spent != c.spent || known != c.known || rest != c.rest {
			t.Errorf("%s = %v %v %v", name, rest, spent, known)
		}
	}
	if got := jsonFieldNames([]byte(`{"email":"a@b.c","rate":{"left":3}}`)); got != "email,rate.left" {
		t.Errorf("names = %s", got)
	}
}

// Same database rules as TestAccountAssignmentWithDatabase; website 990002.
func TestUsageAnswerMovesCustomer(t *testing.T) {
	if os.Getenv("TEST_PANEL_DB") != "1" {
		t.Skip("TEST_PANEL_DB is not set")
	}
	db, err := openPanelDB(Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureAssignTables(db); err != nil {
		t.Fatal(err)
	}
	clean := func() {
		for _, q := range []string{
			`DELETE FROM accounts WHERE website_id=990002`, `DELETE FROM live_sessions WHERE website_id=990002`, `DELETE FROM switch_events WHERE website_id=990002`,
			`DELETE FROM ` + panelUserAccounts + ` WHERE website_id=990002`, `DELETE FROM ` + panelAccountRests + ` WHERE account_id IN (990021,990022)`, `DELETE FROM websites WHERE id=990002`,
		} {
			_, _ = db.Exec(q)
		}
	}
	clean()
	defer clean()
	must := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatal(q, err)
		}
	}
	must(`INSERT INTO websites (id, tool_id, name, domain, secret_key) VALUES (990002,1,'t','usage.test','x')`)
	for _, id := range []int{990021, 990022} {
		must(`INSERT INTO accounts (id, website_id, name, cookie) VALUES (?,990002,'acc','sid=x')`, id)
	}
	for _, user := range []string{"v1", "v2"} {
		must(`INSERT INTO live_sessions (website_id, session_token, username, expires_at, created_at, assigned_account_id) VALUES (990002,?,?,?,'x',990021)`,
			"tok-"+user, user, time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	}
	was := panelProbe
	panelProbe = func(Config, ToolAccount) (bool, string) { return true, "ok" }
	defer func() { panelProbe = was }()

	ask := func(user string, account, page int, body string) string {
		t.Helper()
		r := httptest.NewRequest("GET", "/backend-api/wham/usage", nil)
		r.Header.Set("Authorization", fmt.Sprintf("Bearer %s-%d", user, page))
		resp := &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"application/json"}}, Body: io.NopCloser(strings.NewReader(body))}
		w := httptest.NewRecorder()
		noteUsageAnswer(w, r, Config{PanelDB: "test"}, resp, ToolAccount{ID: account, Name: "acc"}, page, "tok-"+user, user, "/backend-api/wham/usage")
		if raw, _ := io.ReadAll(resp.Body); string(raw) != body {
			t.Fatalf("answer changed: %s", raw)
		}
		return w.Header().Get(accountSwitchHdr)
	}
	on := func(user string) (id int) {
		_ = db.QueryRow(`SELECT assigned_account_id FROM live_sessions WHERE session_token=?`, "tok-"+user).Scan(&id)
		return
	}
	now := time.Now()
	if ask("v1", 990021, 990021, usageBody(now, 60, 5, "")) != "" || on("v1") != 990021 {
		t.Fatal("moved with messages left")
	}
	if ask("v1", 990021, 990021, usageBody(now, 100, 95, "")) != "usage" || on("v1") != 990022 {
		t.Fatalf("not moved, on %d", on("v1"))
	}
	// The old tab asks again: told to reopen, not moved a second time.
	if ask("v1", 990022, 990021, usageBody(now, 100, 95, "")) != "usage" || on("v1") != 990022 {
		t.Fatal("old tab")
	}
	// The other account is full too: nobody is sent in circles.
	if ask("v2", 990022, 990022, usageBody(now, 100, 95, "")) != "" || on("v2") != 990021 {
		t.Fatal("moved although no account has messages")
	}
}
