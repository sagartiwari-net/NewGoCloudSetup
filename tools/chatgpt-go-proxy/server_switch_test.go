package main

import (
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

// The panel tables in memory. Only MySQL's upsert has to be written the SQLite way.
type panelTestDriver struct{ driver.Driver }
type panelTestConn struct{ driver.Conn }

var mysqlValue = regexp.MustCompile(`VALUES\((\w+)\)`)

func (d panelTestDriver) Open(name string) (driver.Conn, error) {
	c, err := d.Driver.Open(name)
	return panelTestConn{c}, err
}

func (c panelTestConn) Prepare(q string) (driver.Stmt, error) {
	if head, set, ok := strings.Cut(q, "ON DUPLICATE KEY UPDATE"); ok {
		q = head + "ON CONFLICT DO UPDATE SET" + mysqlValue.ReplaceAllString(set, "excluded.$1")
	}
	return c.Conn.Prepare(q)
}

var registerPanelTest = sync.OnceFunc(func() {
	plain, _ := sql.Open("sqlite", ":memory:")
	sql.Register("panel-test", panelTestDriver{plain.Driver()})
	plain.Close()
})

func usePanelTestDB(t *testing.T) *sql.DB {
	t.Helper()
	registerPanelTest()
	db, err := sql.Open("panel-test", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	oldDB, oldErr, oldReady := panelDB, panelDBErr, assignTablesReady
	panelDB, panelDBErr, assignTablesReady = db, nil, false
	t.Cleanup(func() { panelDB, panelDBErr, assignTablesReady = oldDB, oldErr, oldReady; db.Close() })
	for _, q := range []string{
		`CREATE TABLE websites (id INTEGER PRIMARY KEY, tool_id INT, domain TEXT)`,
		`CREATE TABLE accounts (id INTEGER PRIMARY KEY, website_id INT, name TEXT, cookie TEXT, status TEXT DEFAULT 'active', user_agent TEXT DEFAULT '', proxy TEXT DEFAULT '', user_agent_id INT, proxy_id INT, show_limit INT DEFAULT 0, last_used_at TEXT DEFAULT '', failure_count INT DEFAULT 0)`,
		`CREATE TABLE user_agents (id INTEGER PRIMARY KEY, user_agent TEXT)`,
		`CREATE TABLE proxies (id INTEGER PRIMARY KEY, endpoint TEXT)`,
		`CREATE TABLE account_cookie_links (follower_account_id INT, source_account_id INT)`,
		`CREATE TABLE live_sessions (id INTEGER PRIMARY KEY, website_id INT, session_token TEXT, username TEXT, expires_at TEXT, assigned_account_id INT)`,
		`CREATE TABLE switch_events (website_id INT, username TEXT, from_account_name TEXT, to_account_name TEXT, reason TEXT, switched_at TEXT)`,
		`INSERT INTO websites VALUES (1,5,'owner.test'),(2,5,'reseller.test'),(3,6,'othertool.test')`,
		`INSERT INTO accounts (id,website_id,name,cookie) VALUES (11,1,'Secret One','sid=srv11'),(12,1,'Secret Two','sid=srv12'),(13,1,'Secret Three','sid=srv13'),(14,1,'Secret Four','sid=srv14'),(21,2,'Reseller A','sid=srv21'),(31,3,'Other','sid=srv31'),(32,3,'Other','sid=srv32')`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(q, err)
		}
	}
	// Login answers are remembered per cookie, also between runs.
	if _, err := db.Exec(`UPDATE accounts SET cookie = cookie || ?`, fmt.Sprint("-", time.Now().UnixNano())); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestCustomerChangesServer(t *testing.T) {
	db := usePanelTestDB(t)
	oldConfig, oldTime, oldProbe := currentConfig, configModTime, panelProbe
	currentConfig = Config{PanelDB: "test", PublicHost: "owner.test", PublicScheme: "http"}
	configModTime = time.Now().Add(time.Hour)
	answers := map[int]string{}
	panelProbe = func(_ Config, acc ToolAccount) (bool, string) {
		switch a := answers[acc.ID]; a {
		case "":
			return true, "ok"
		case "logged_out":
			return false, a
		default:
			return true, a
		}
	}
	t.Cleanup(func() { currentConfig, configModTime, panelProbe = oldConfig, oldTime, oldProbe })

	login := func(user string, site, account int) {
		t.Helper()
		if _, err := db.Exec(`INSERT INTO live_sessions (website_id,session_token,username,expires_at,assigned_account_id) VALUES (?,?,?,?,?)`,
			site, "srv-"+user, user, time.Now().Add(time.Hour).UTC().Format(time.RFC3339), account); err != nil {
			t.Fatal(err)
		}
		panelSess.Store("srv-"+user, &panelGateSession{username: user, websiteID: site, expires: time.Now().Add(time.Hour)})
		t.Cleanup(func() { panelSess.Delete("srv-" + user) })
	}
	call := func(method, user string, id int, auth string) (int, string) {
		r := httptest.NewRequest(method, fmt.Sprintf("/api/servers?id=%d", id), nil)
		r.AddCookie(&http.Cookie{Name: "ct_session", Value: "srv-" + user})
		r.Header.Set("Authorization", auth)
		w := httptest.NewRecorder()
		serversHandler(w, r)
		return w.Code, w.Body.String()
	}
	list := func(user string) string {
		t.Helper()
		_, body := call("GET", user, 0, "")
		if strings.Contains(body, "Secret") || strings.Contains(body, "sid=") || strings.Contains(body, "Reseller") {
			t.Fatalf("account details reached the customer: %s", body)
		}
		var d struct{ Servers []serverChoice }
		if err := json.Unmarshal([]byte(body), &d); err != nil {
			t.Fatal(body, err)
		}
		out := ""
		for _, s := range d.Servers {
			out += fmt.Sprintf("%s=%d", s.Name, s.ID)
			if s.Current {
				out += "*"
			}
			out += s.State + " "
		}
		return strings.TrimSpace(out)
	}
	on := func(user string) (id int) {
		_ = db.QueryRow(`SELECT assigned_account_id FROM live_sessions WHERE session_token=?`, "srv-"+user).Scan(&id)
		return
	}
	login("amy", 1, 11)
	login("bob", 2, 21)
	login("eve", 3, 31)

	if got := list("amy"); got != "Server 1=11* Server 2=12 Server 3=13 Server 4=14" {
		t.Fatal(got)
	}
	if code, body := call("POST", "amy", 12, "Bearer amy-page"); code != 200 || on("amy") != 12 {
		t.Fatal(code, body, on("amy"))
	}
	if got := list("amy"); got != "Server 1=11 Server 2=12* Server 3=13 Server 4=14" {
		t.Fatal("the numbers moved: ", got)
	}
	// Another open tab still has the old account's token.
	if limitedTabs.owner("Bearer amy-page", 12) != 11 || !limitedTabs.wasChosen("Bearer amy-page") {
		t.Fatal("old tab is taken for the new account")
	}
	// The next visit stays on the chosen server.
	if acc, err := claimPanelAccount(currentConfig, 1, "amy"); err != nil || acc.ID != 12 {
		t.Fatal("choice forgotten", acc.ID, err)
	}

	answers[13], answers[14] = "logged_out", "probe_dial_soft:proxy"
	restPanelAccount(db, 11, time.Now().Add(time.Hour), "test")
	for id, want := range map[int]string{11: "limit", 13: "down", 14: "down", 21: "down", 99: "down"} {
		if code, body := call("POST", "amy", id, ""); code < 400 || !strings.Contains(body, want) || on("amy") != 12 {
			t.Errorf("server %d: %d %s, now on %d", id, code, body, on("amy"))
		}
	}
	if got := list("amy"); got != "Server 1=11limit Server 2=12* Server 3=13down Server 4=14" {
		t.Error(got)
	}
	// The chosen server runs out of messages: the automatic move still works, and the
	// choice stays the customer's home.
	answers[14] = ""
	if !moveCustomer(currentConfig, ToolAccount{ID: 12, Name: "x"}, "srv-amy", "amy", "", time.Hour, "t") || on("amy") != 14 {
		t.Error("not moved after the limit, on", on("amy"))
	}
	if u := loadUserAccount(db, 1, "amy"); u.home != 12 {
		t.Error("home is", u.home)
	}
	restPanelAccount(db, 21, time.Now().Add(time.Hour), "test")

	if got := list("bob"); got != "Server 1=21*limit" {
		t.Error(got)
	}
	if code, _ := call("POST", "bob", 12, ""); code != 404 || on("bob") != 21 {
		t.Error("a reseller's customer reached another website's account")
	}
	if code, _ := call("POST", "eve", 32, ""); code != 403 {
		t.Error("another tool's session was accepted", code)
	}
	if code, _ := call("GET", "nobody", 0, ""); code != 401 {
		t.Error("no session", code)
	}
}
