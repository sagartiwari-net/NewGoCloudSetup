package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func myAutomationSeller(t *testing.T, s *server, name string, websites ...int) string {
	t.Helper()
	res, err := s.db.Exec(`INSERT INTO operators (username, password_hash, role, status) VALUES (?, 'x', 'reseller', 'active')`, name)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	for _, website := range websites {
		if _, err := s.db.Exec(`INSERT INTO operator_websites (operator_id, website_id) VALUES (?,?)`, id, website); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.db.Exec(`INSERT INTO admin_sessions (token, operator_id, expires_at) VALUES (?,?,?)`, name+"-token", id, time.Now().Add(time.Hour).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	return name + "-token"
}

func myAutomationSite(t *testing.T, s *server, name, kind string) int {
	t.Helper()
	res, err := s.db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, kind) VALUES (1,?,?,'x',?)`, name, name+".example", kind)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	return int(id)
}

func TestMyAutomationOnlyOwnTools(t *testing.T) {
	useAutomationRecipe(t, &scriptedRecipe{failLogin: true})
	s, mux := openAutomationTestDB(t)
	siteA, siteB := myAutomationSite(t, s, "tool-a", ""), myAutomationSite(t, s, "tool-b", "")
	credA, credB := insertAutomationCredential(t, s, "old-pass-a"), insertAutomationCredential(t, s, "old-pass-b")
	jobA, jobB := insertAutomationJob(t, s, "job a", credA, siteA, 0), insertAutomationJob(t, s, "job b", credB, siteB, 0)
	a := myAutomationSeller(t, s, "seller-a", siteA)
	none := myAutomationSeller(t, s, "seller-none")
	for i, job := range []int{jobA, jobB} {
		row, _ := s.loadAutomationJob(job)
		s.writeAutomationLog(row, "info", fmt.Sprintf("log-of-%c", 'a'+i), nil)
	}
	call := func(method, path, body, token string, want int) string {
		t.Helper()
		rec := callAuth(t, mux, method, path, body, token)
		if rec.Code != want {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	call(http.MethodGet, "/api/my-automation", "", "", 401)
	if got := call(http.MethodGet, "/api/my-automation", "", none, 200); !strings.Contains(got, `"items":[]`) {
		t.Fatalf("a reseller without automation sees %s", got)
	}
	list := call(http.MethodGet, "/api/my-automation", "", a, 200)
	if !strings.Contains(list, "tool-a") || strings.Contains(list, "tool-b") || strings.Contains(list, "old-pass") {
		t.Fatalf("list = %s", list)
	}
	for _, query := range []string{"", fmt.Sprintf("?jobId=%d", jobB)} {
		if logs := call(http.MethodGet, "/api/my-automation/logs"+query, "", a, 200); strings.Contains(logs, "log-of-b") || (query == "" && !strings.Contains(logs, "log-of-a")) {
			t.Fatalf("logs%s = %s", query, logs)
		}
	}
	// Someone else's job, and every master route, stay closed.
	login := `{"username":"new-user","password":"new-pass"}`
	call(http.MethodPost, fmt.Sprintf("/api/my-automation/%d/login", jobB), login, a, 404)
	call(http.MethodPost, fmt.Sprintf("/api/my-automation/%d/run", jobB), "", a, 404)
	for _, route := range [][2]string{
		{"GET", "/api/automation/options"}, {"GET", "/api/automation/credentials"}, {"POST", "/api/automation/credentials"}, {"DELETE", "/api/automation/credentials?id=1"},
		{"GET", "/api/automation/storage"}, {"GET", "/api/automation/storage/1"}, {"POST", "/api/automation/storage"},
		{"GET", "/api/automation/jobs"}, {"POST", "/api/automation/jobs"}, {"POST", "/api/automation/jobs/bulk"}, {"POST", "/api/automation/jobs/unstick"}, {"DELETE", "/api/automation/jobs?id=1"},
		{"GET", "/api/automation/logs"}, {"DELETE", "/api/automation/logs"},
	} {
		call(route[0], route[1], "", a, 403)
	}
	// Own login: a new account needs its password, and extra fields change nothing else.
	call(http.MethodPost, fmt.Sprintf("/api/my-automation/%d/login", jobA), `{"username":"new-user"}`, a, 400)
	call(http.MethodPost, fmt.Sprintf("/api/my-automation/%d/login", jobA), fmt.Sprintf(`{"username":"new-user","password":"new-pass","id":%d,"name":"hack","provider":"azad","credential_id":%d}`, credB, credB), a, 200)
	read := func(cred int) (name, provider, username, password string) {
		var enc string
		if err := s.db.QueryRow(`SELECT name, provider, username, password_enc FROM automation_credentials WHERE id=?`, cred).Scan(&name, &provider, &username, &enc); err != nil {
			t.Fatal(err)
		}
		password, _ = decryptAutomation(enc)
		return
	}
	if n, p, u, pw := read(credA); n != "Markhor" || p != "markhor" || u != "new-user" || pw != "new-pass" {
		t.Fatalf("own login = %s %s %s", n, p, u)
	}
	if _, _, u, pw := read(credB); u != "portal-user" || pw != "old-pass-b" {
		t.Fatal("another reseller's login changed")
	}
	// Running: blocked while a job runs, right after a run, and when turned off.
	set := func(q string, args ...any) {
		t.Helper()
		if _, err := s.db.Exec(q, args...); err != nil {
			t.Fatal(err)
		}
	}
	run := fmt.Sprintf("/api/my-automation/%d/run", jobA)
	set(`UPDATE automation_jobs SET running=1 WHERE id=?`, jobA)
	call(http.MethodPost, run, "", a, 409)
	call(http.MethodPost, fmt.Sprintf("/api/my-automation/%d/login", jobA), login, a, 409)
	set(`UPDATE automation_jobs SET running=0, last_run_at=? WHERE id=?`, time.Now().UTC().Format(time.RFC3339), jobA)
	call(http.MethodPost, run, "", a, 429)
	set(`UPDATE automation_jobs SET last_run_at='', enabled=0 WHERE id=?`, jobA)
	call(http.MethodPost, run, "", a, 400)
	set(`UPDATE automation_jobs SET enabled=1, next_run_at='2999-01-01T00:00:00Z'`)
	call(http.MethodPost, run, "", a, 200)
	deadline := time.Now().Add(5 * time.Second)
	for {
		var last string
		_ = s.db.QueryRow(`SELECT last_result FROM automation_jobs WHERE id=?`, jobA).Scan(&last)
		if last != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("run did not start the job")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var other string
	_ = s.db.QueryRow(`SELECT last_result FROM automation_jobs WHERE id=?`, jobB).Scan(&other)
	if other != "" {
		t.Fatal("the run started another reseller's job")
	}
}

func TestMyAutomationSharedLoginIsLocked(t *testing.T) {
	for _, kind := range []string{"job", "session", "recloud"} {
		t.Run(kind, func(t *testing.T) {
			s, mux := openAutomationTestDB(t)
			siteKind := ""
			if kind == "recloud" {
				siteKind = "recloud"
			}
			mine, foreign := myAutomationSite(t, s, "tool-a", siteKind), myAutomationSite(t, s, "tool-b", "")
			cred := insertAutomationCredential(t, s, "old-pass")
			job := insertAutomationJob(t, s, "job a", cred, mine, 0)
			token := myAutomationSeller(t, s, "seller-a", mine)
			exec := func(q string, args ...any) int {
				t.Helper()
				res, err := s.db.Exec(q, args...)
				if err != nil {
					t.Fatal(err)
				}
				id, _ := res.LastInsertId()
				return int(id)
			}
			path := fmt.Sprintf("/api/my-automation/%d/login", job)
			body := `{"username":"portal-user","password":"new-pass"}`
			if kind != "recloud" {
				if rec := callAuth(t, mux, http.MethodPost, path, body, token); rec.Code != 200 {
					t.Fatalf("own login = %d %s", rec.Code, rec.Body.String())
				}
			}
			switch kind {
			case "job":
				insertAutomationJob(t, s, "job b", cred, foreign, 0)
			case "session":
				exec(`UPDATE automation_jobs SET job_kind='session' WHERE id=?`, insertAutomationJob(t, s, "home", cred, mine, 0))
			}
			if rec := callAuth(t, mux, http.MethodPost, path, body, token); rec.Code != 403 {
				t.Fatalf("shared login = %d %s", rec.Code, rec.Body.String())
			}
			list := callAuth(t, mux, http.MethodGet, "/api/my-automation", "", token).Body.String()
			if !strings.Contains(list, "tool-a") || !strings.Contains(list, `"can_edit":false`) || strings.Contains(list, "portal-user") {
				t.Fatalf("list = %s", list)
			}
		})
	}
}

// Websites pooled behind the reseller's tool keep following it, unseen, when the login changes.
func TestMyAutomationPoolFollowsNewLogin(t *testing.T) {
	s, mux := openAutomationTestDB(t)
	s.ensureCookieLinks()
	exec := func(q string, args ...any) int {
		t.Helper()
		res, err := s.db.Exec(q, args...)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return int(id)
	}
	mine, pooled := myAutomationSite(t, s, "tool-a", ""), myAutomationSite(t, s, "pool-only", "")
	source := exec(`INSERT INTO accounts (website_id, name, cookie, status) VALUES (?,'a','old','active')`, mine)
	follower := exec(`INSERT INTO accounts (website_id, name, cookie, status) VALUES (?,'pool-only-account','old','active')`, pooled)
	exec(`INSERT INTO account_cookie_links (follower_account_id, source_account_id, created_at) VALUES (?,?,'')`, follower, source)
	job := insertAutomationJob(t, s, "job a", insertAutomationCredential(t, s, "old-pass"), mine, source)
	exec(`INSERT INTO automation_job_sites (job_id, website_id) VALUES (?,?)`, job, pooled)
	token := myAutomationSeller(t, s, "seller-a", mine)

	rec := callAuth(t, mux, http.MethodPost, fmt.Sprintf("/api/my-automation/%d/login", job), `{"username":"new-user","password":"new-pass"}`, token)
	if rec.Code != 200 {
		t.Fatalf("save = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := s.writeAutomationAccountCookie(automationSite{ID: mine}, source, "new"); err != nil {
		t.Fatal(err)
	}
	s.shareCookieFrom(source)
	var cookie string
	if err := s.db.QueryRow(`SELECT cookie FROM accounts WHERE id=?`, follower).Scan(&cookie); err != nil || cookie != "new" {
		t.Fatalf("pooled account has cookie %q, %v", cookie, err)
	}
	for _, path := range []string{"/api/my-automation", "/api/my-automation/logs", "/api/accounts", "/api/websites"} {
		if body := callAuth(t, mux, http.MethodGet, path, "", token).Body.String(); strings.Contains(body, "pool-only") {
			t.Errorf("%s shows the pool: %s", path, body)
		}
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		if rec := callAuth(t, mux, method, "/api/cookie-links", "{}", token); rec.Code != 403 {
			t.Errorf("%s cookie links = %d", method, rec.Code)
		}
	}
}

func TestMyAutomationMessageHidesOtherSites(t *testing.T) {
	for _, c := range []struct {
		in, kind, want string
		failed         bool
	}{
		{"wrote cookie to Mine; wrote cookie to Secret Site", "", "login saved to the tool", false},
		{"could not refresh Secret Site", "", "could not refresh a linked tool", true},
		{"login page still shown at supplier.example/login", "recloud", "login did not work, contact the admin", true},
		{"session still valid", "", "session still valid", false},
	} {
		if got := myAutomationMessage(c.in, c.failed, c.kind); got != c.want {
			t.Errorf("%q = %q", c.in, got)
		}
	}
}

// A reseller with several accounts of one tool sees each account's name, so they can tell the rows
// apart. A login the admin manages keeps its name hidden, like its username.
func TestMyAutomationShowsAccountName(t *testing.T) {
	useAutomationRecipe(t, &scriptedRecipe{failLogin: true})
	s, mux := openAutomationTestDB(t)
	site, other := myAutomationSite(t, s, "tool-a", ""), myAutomationSite(t, s, "tool-b", "")
	one, two, shared := insertAutomationCredential(t, s, "p1"), insertAutomationCredential(t, s, "p2"), insertAutomationCredential(t, s, "p3")
	for id, name := range map[int]string{one: "Acc One", two: "Acc Two", shared: "Pool Account"} {
		if _, err := s.db.Exec(`UPDATE automation_credentials SET name=? WHERE id=?`, name, id); err != nil {
			t.Fatal(err)
		}
	}
	jobOne := insertAutomationJob(t, s, "job one", one, site, 0)
	insertAutomationJob(t, s, "job two", two, site, 0)
	insertAutomationJob(t, s, "job shared", shared, site, 0)
	insertAutomationJob(t, s, "job elsewhere", shared, other, 0)
	seller := myAutomationSeller(t, s, "seller-names", site)
	row, _ := s.loadAutomationJob(jobOne)
	s.writeAutomationLog(row, "info", "ran", nil)

	list := callAuth(t, mux, http.MethodGet, "/api/my-automation", "", seller).Body.String()
	for _, want := range []string{`"account":"Acc One"`, `"account":"Acc Two"`} {
		if !strings.Contains(list, want) {
			t.Fatalf("list misses %s: %s", want, list)
		}
	}
	if strings.Contains(list, "Pool Account") {
		t.Fatalf("list shows an admin-managed account name: %s", list)
	}
	logs := callAuth(t, mux, http.MethodGet, "/api/my-automation/logs", "", seller).Body.String()
	if !strings.Contains(logs, `"account":"Acc One"`) {
		t.Fatalf("logs miss the account name: %s", logs)
	}
}
