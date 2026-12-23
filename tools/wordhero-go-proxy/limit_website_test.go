package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const limitTestKey = whWordsKey

// Needs a throwaway MySQL with the panel schema: GT4RENTS_MYSQL_DB must end in _test.
// Site A (9101) is the owner host, site B (9102) a reseller. Both have a customer "test"; B logged in last.
func limitTestDB(t *testing.T) *sql.DB {
	t.Helper()
	if !strings.HasSuffix(os.Getenv("GT4RENTS_MYSQL_DB"), "_test") {
		t.Skip("set GT4RENTS_MYSQL_* to a database ending in _test")
	}
	db, err := openPanelDB(loadConfig())
	if err != nil {
		t.Fatal(err)
	}
	run := func(q string, args ...any) {
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	run(`DELETE FROM user_meters WHERE user_id IN (9201, 9202)`)
	run(`DELETE FROM panel_users WHERE website_id IN (9101, 9102)`)
	run(`DELETE FROM usage_events WHERE website_id IN (9101, 9102)`)
	run(`DELETE FROM live_sessions WHERE website_id IN (9101, 9102)`)
	run(`DELETE FROM websites WHERE id IN (9101, 9102)`)
	exp := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	now := time.Now().UTC().Format(time.RFC3339)
	for i, s := range []struct {
		domain, token string
		limit         int
	}{{loadConfig().PublicHost, "limit-a", 100}, {"limit-b.example", "limit-b", 7}} {
		run(`INSERT INTO websites (id, tool_id, name, domain, secret_key) VALUES (?,9001,?,?,'x')`, 9101+i, s.domain, s.domain)
		run(`INSERT INTO live_sessions (website_id, session_token, username, expires_at, created_at) VALUES (?,?,'test',?,?)`, 9101+i, s.token, exp, now)
		run(`INSERT INTO panel_users (id, website_id, username, status) VALUES (?,?,'test','active')`, 9201+i, 9101+i)
		run(`INSERT INTO user_meters (user_id, "key", label, reset_days, used, "limit", is_custom) VALUES (?,?,'x',1,0,?,1)`, 9201+i, limitTestKey, s.limit)
	}
	return db
}

func limitTestRequest(token, target string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, target, nil)
	r.AddCookie(&http.Cookie{Name: "ct_session", Value: token})
	return r
}

func limitTestUsed(t *testing.T, db *sql.DB) (a, b, eventsA, eventsB int) {
	t.Helper()
	for i, p := range []*int{&a, &b} {
		if err := db.QueryRow(`SELECT used FROM user_meters WHERE user_id=? AND "key"=?`, 9201+i, limitTestKey).Scan(p); err != nil {
			t.Fatal(err)
		}
	}
	_ = db.QueryRow(`SELECT COUNT(*) FROM usage_events WHERE website_id=9101`).Scan(&eventsA)
	_ = db.QueryRow(`SELECT COUNT(*) FROM usage_events WHERE website_id=9102`).Scan(&eventsB)
	return
}

func TestLimitsShownPerWebsite(t *testing.T) {
	limitTestDB(t)
	for token, want := range map[string]float64{"limit-a": 100, "limit-b": 7} {
		w := httptest.NewRecorder()
		userLimitsAPIHandler(w, limitTestRequest(token, "/"))
		var got map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		if got["credit_limit"] != want {
			t.Errorf("%s limit = %v, want %v (status %d)", token, got["credit_limit"], want, w.Code)
		}
	}
}
