package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func ids(accounts []ToolAccount) string {
	out := ""
	for _, a := range accounts {
		out += string(rune('0' + a.ID))
	}
	return out
}

func TestOrderAccounts(t *testing.T) {
	all := []ToolAccount{{ID: 1}, {ID: 2}, {ID: 3}, {ID: 4}}
	for name, c := range map[string]struct {
		u       userAccount
		resting map[int]string
		loads   map[int]int
		want    string
	}{
		"new customer gets the least loaded": {userAccount{}, nil, map[int]int{1: 5, 2: 1, 3: 3, 4: 1}, "2431"},
		"home first even when busy":          {userAccount{found: true, home: 1}, nil, map[int]int{1: 50}, "1234"},
		"home, then the temporary account":   {userAccount{found: true, home: 4, temp: 3}, nil, nil, "4312"},
		"resting home goes last":             {userAccount{found: true, home: 1, temp: 3}, map[int]string{1: "2026-01-01T02"}, nil, "3241"},
		"all resting keeps home first":       {userAccount{found: true, home: 3}, map[int]string{1: "d", 2: "b", 3: "z", 4: "a"}, nil, "3421"},
	} {
		if got := ids(orderAccounts(all, c.u, c.resting, c.loads)); got != c.want {
			t.Errorf("%s: %s want %s", name, got, c.want)
		}
	}
}

func TestNextUserAccount(t *testing.T) {
	now := time.Date(2026, 12, 24, 12, 0, 0, 0, time.UTC)
	stamp := func(ago time.Duration) string { return now.Add(-ago).Format(time.RFC3339) }
	home := userAccount{found: true, home: 1}
	for name, c := range map[string]struct {
		u      userAccount
		chosen int
		state  homeState
		want   userAccount
	}{
		"first visit":              {userAccount{}, 2, homeRemoved, userAccount{true, 2, 0, ""}},
		"home is back":             {userAccount{true, 1, 2, stamp(time.Hour)}, 1, homeUsable, home},
		"home just went down":      {home, 2, homeDown, userAccount{true, 1, 2, stamp(0)}},
		"home still down":          {userAccount{true, 1, 2, stamp(5 * time.Hour)}, 3, homeDown, userAccount{true, 1, 3, stamp(5 * time.Hour)}},
		"home down over a day":     {userAccount{true, 1, 2, stamp(25 * time.Hour)}, 2, homeDown, userAccount{true, 2, 0, ""}},
		"a limit never moves home": {userAccount{true, 1, 2, stamp(99 * time.Hour)}, 2, homeResting, userAccount{true, 1, 2, ""}},
		"home deleted":             {home, 3, homeRemoved, userAccount{true, 3, 0, ""}},
	} {
		if got := nextUserAccount(c.u, c.chosen, c.state, now); got != c.want {
			t.Errorf("%s: %+v want %+v", name, got, c.want)
		}
	}
}

func TestUsageLimit(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	for name, c := range map[string]struct {
		status int
		body   string
		hit    bool
		rest   time.Duration
	}{
		"cap with time":       {429, `{"detail":{"clears_in":5400,"code":"model_cap_exceeded","message":"x"}}`, true, 90 * time.Minute},
		"usage limit no time": {429, `{"error":{"type":"usage_limit_reached","message":"x"}}`, true, time.Hour},
		"text only":           {429, `{"detail":"You've reached our limit of messages per hour. Please try again later."}`, true, time.Hour},
		"weekly is shortened": {429, `{"detail":{"clears_in":600000,"code":"model_cap_exceeded"}}`, true, 6 * time.Hour},
		"end time":            {429, `{"detail":{"resets_at":1800007200,"code":"usage_limit_reached"}}`, true, 2 * time.Hour},
		"too many requests":   {429, `{"detail":"Too many requests"}`, false, 0},
		"unusual activity":    {429, `{"detail":{"message":"Unusual activity has been detected from your device. usage limit"}}`, false, 0},
		"concurrent":          {429, `{"detail":"Only one message at a time. Please allow any other responses to complete."}`, false, 0},
		"not a refusal":       {200, `{"detail":{"clears_in":5400,"code":"model_cap_exceeded"}}`, false, 0},
		"cloudflare page":     {429, `<html>usage limit</html>`, false, 0},
	} {
		rest, _, hit := usageLimit(c.status, []byte(c.body), now)
		if hit != c.hit || rest != c.rest {
			t.Errorf("%s: hit=%v rest=%s", name, hit, rest)
		}
	}
}

func TestLimitedTabKeepsItsAccount(t *testing.T) {
	l := &limitedPages{pages: map[[32]byte]limitedPage{}}
	l.add("Bearer old", 1)
	l.add("", 1)
	if l.owner("Bearer old", 2) != 1 || l.owner("Bearer new", 2) != 2 || l.owner("", 2) != 2 {
		t.Fatal("wrong page owner")
	}
}

// Needs a throwaway copy of the panel tables: GT4RENTS_MYSQL_* plus TEST_PANEL_DB=1. It uses
// website 990001 only and removes everything it adds.
func TestAccountAssignmentWithDatabase(t *testing.T) {
	if os.Getenv("TEST_PANEL_DB") != "1" {
		t.Skip("TEST_PANEL_DB is not set")
	}
	cfg := Config{}
	db, err := openPanelDB(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := ensureAssignTables(db); err != nil {
		t.Fatal(err)
	}
	const site = 990001
	clean := func() {
		for _, q := range []string{
			`DELETE FROM accounts WHERE website_id=990001`, `DELETE FROM live_sessions WHERE website_id=990001`,
			`DELETE FROM switch_events WHERE website_id=990001`, `DELETE FROM logout_events WHERE website_id=990001`,
			`DELETE FROM telegram_deliveries WHERE website_id=990001`, `DELETE FROM account_cookie_links WHERE follower_account_id=990012`,
			`DELETE FROM ` + panelUserAccounts + ` WHERE website_id=990001`, `DELETE FROM ` + panelAccountRests + ` WHERE account_id BETWEEN 990010 AND 990019`,
			`DELETE FROM websites WHERE id=990001`,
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
	must(`INSERT INTO websites (id, tool_id, name, domain, secret_key) VALUES (?,1,'t','assign.test','x')`, site)
	for _, id := range []int{990010, 990011, 990012} {
		must(`INSERT INTO accounts (id, website_id, name, cookie) VALUES (?,?,?,'sid=x')`, id, site, "acc")
	}
	for id := 990010; id <= 990012; id++ {
		// The background re-check of a left account is not part of this test.
		logoutConfirmSeen.Store(id, time.Now())
	}
	dead := map[int]bool{}
	was := panelProbe
	panelProbe = func(_ Config, acc ToolAccount) (bool, string) {
		if dead[acc.ID] {
			return false, "logged_out"
		}
		return true, "ok"
	}
	defer func() { panelProbe = was }()

	open := func(user string) int {
		t.Helper()
		acc, err := claimPanelAccount(cfg, site, user)
		if err != nil {
			t.Fatal(user, err)
		}
		must(`DELETE FROM live_sessions WHERE website_id=? AND username=?`, site, user)
		must(`INSERT INTO live_sessions (website_id, session_token, username, expires_at, created_at, assigned_account_id) VALUES (?,?,?,?,?,?)`,
			site, "tok-"+user, user, time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "x", acc.ID)
		return acc.ID
	}
	a, b, c := open("u1"), open("u2"), open("u3")
	if a == b || b == c || a == c {
		t.Fatalf("customers not spread: %d %d %d", a, b, c)
	}
	for i := 0; i < 3; i++ {
		if open("u1") != a || open("u2") != b {
			t.Fatal("customer lost their account")
		}
	}

	// Home logged out: temporary account, the same one again, then home.
	dead[a] = true
	temp := open("u1")
	if temp == a || open("u1") != temp {
		t.Fatal("no steady temporary account")
	}
	dead[a] = false
	if open("u1") != a {
		t.Fatal("customer did not return home")
	}

	// Out of messages, through the real answer path.
	send := func(user string, account int, auth, body string) (*httptest.ResponseRecorder, bool, *http.Response) {
		r := httptest.NewRequest("POST", "/backend-api/f/conversation", nil)
		r.Header.Set("Authorization", auth)
		resp := &http.Response{StatusCode: 429, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body))}
		w := httptest.NewRecorder()
		cfg := Config{PanelDB: "test"}
		done := moveOnUsageLimit(w, r, cfg, resp, ToolAccount{ID: account, Name: "x"}, "tok-"+user, user, "/backend-api/f/conversation")
		return w, done, resp
	}
	const capped = `{"detail":{"clears_in":3600,"code":"model_cap_exceeded"}}`
	if _, done, resp := send("u1", a, "t0", `{"detail":"Too many requests"}`); done {
		t.Fatal("an ordinary 429 moved the customer")
	} else if raw, _ := io.ReadAll(resp.Body); string(raw) != `{"detail":"Too many requests"}` {
		t.Fatalf("original answer lost: %s", raw)
	}
	w, done, _ := send("u1", a, "t1", capped)
	if !done || w.Header().Get(accountSwitchHdr) == "" {
		t.Fatal("customer was not moved")
	}
	var now int
	_ = db.QueryRow(`SELECT assigned_account_id FROM live_sessions WHERE session_token='tok-u1'`).Scan(&now)
	if now == a || now == 0 {
		t.Fatalf("session still on %d", now)
	}
	if got := open("u1"); got != now {
		t.Fatalf("a resting home was handed out: %d", got)
	}
	var home, failures, logouts int
	_ = db.QueryRow(`SELECT home_account_id FROM `+panelUserAccounts+` WHERE website_id=? AND username='u1'`, site).Scan(&home)
	_ = db.QueryRow(`SELECT failure_count FROM accounts WHERE id=?`, a).Scan(&failures)
	_ = db.QueryRow(`SELECT COUNT(*) FROM logout_events WHERE website_id=?`, site).Scan(&logouts)
	if home != a || failures != 0 || logouts != 0 {
		t.Fatalf("home=%d failures=%d logouts=%d", home, failures, logouts)
	}
	must(`UPDATE `+panelAccountRests+` SET rest_until=? WHERE account_id=?`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339), a)
	if open("u1") != a {
		t.Fatal("customer did not return after the limit ended")
	}

	// Everything out of messages: ChatGPT's own message is shown, opening still works.
	for _, id := range []int{990010, 990011, 990012} {
		restPanelAccount(db, id, time.Now().Add(time.Hour), "test")
	}
	if _, done, _ := send("u2", b, "t2", capped); done {
		t.Fatal("moved to an account that is out of messages")
	}
	if open("u2") != b {
		t.Fatal("customer turned away while every account rests")
	}

	// A linked account is the same ChatGPT login, so it rests as well.
	must(`DELETE FROM ` + panelAccountRests + ` WHERE account_id BETWEEN 990010 AND 990019`)
	must(`INSERT INTO account_cookie_links (follower_account_id, source_account_id, created_at) VALUES (990012, 990011, 'x')`)
	restPanelAccount(db, 990012, time.Now().Add(time.Hour), "test")
	if got := restingAccounts(db, []ToolAccount{{ID: 990010}, {ID: 990011}, {ID: 990012}}, time.Now()); len(got) != 2 || got[990010] != "" {
		t.Fatalf("linked rest = %v", got)
	}
	must(`DELETE FROM account_cookie_links WHERE follower_account_id=990012`)
	must(`DELETE FROM ` + panelAccountRests + ` WHERE account_id BETWEEN 990010 AND 990019`)

	// Home removed in the panel: a new home straight away.
	must(`DELETE FROM accounts WHERE id=?`, a)
	moved := open("u1")
	_ = db.QueryRow(`SELECT home_account_id FROM `+panelUserAccounts+` WHERE website_id=? AND username='u1'`, site).Scan(&home)
	if home != moved || moved == a {
		t.Fatalf("home=%d moved=%d", home, moved)
	}

	// Logged out in the middle of a session.
	events := func() (n int) {
		_ = db.QueryRow(`SELECT COUNT(*) FROM logout_events WHERE website_id=?`, site).Scan(&n)
		return n
	}
	before := events()
	if _, err := panelSwitchAccount(cfg, "tok-u1", moved, "x", "", "api_auth:Forbidden"); err != errAccountStillSignedIn || events() != before {
		t.Fatalf("one refused call moved a customer or was reported as a logout: %v", err)
	}
	dead[moved] = true
	next, err := panelSwitchAccount(cfg, "tok-u1", moved, "x", "", "html_failover:session_probe:logged_out")
	if err != nil || next.ID == moved {
		t.Fatalf("no switch: %v %v", next.ID, err)
	}
	dead[next.ID] = true
	if _, err := panelSwitchAccount(cfg, "tok-u1", next.ID, "x", "", "html_failover:session_probe:logged_out"); err == nil {
		t.Fatal("a dead account was handed out")
	}
	if events() <= before {
		t.Fatal("a real logout was not reported")
	}
}
