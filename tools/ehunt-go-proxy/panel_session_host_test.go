package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestPanelSessionFromOwnerHostIsRejectedOnTanveerHost(t *testing.T) {
	db := openEHuntPanelTestDB(t)
	seedEHuntPanelHosts(t, db)
	token := "owner-session-token"
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO live_sessions (website_id, session_token, username, client_ip, fingerprint, expires_at, created_at, assigned_account_id) VALUES (1, ?, 'owner-user', '', '', ?, ?, 0)`, token, expires, expires); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "https://eht.prideseotools.com/dashboard-v2", nil)
	req.Host = "eht.prideseotools.com"
	req.AddCookie(&http.Cookie{Name: "ct_session", Value: token})
	if user, err := panelSessionUsername(req); err == nil {
		t.Fatalf("owner session opened Tanveer EHunt as %q", user)
	}
}

func TestPanelSessionFromOwnerHostIsRejectedOnAmzPremiumHost(t *testing.T) {
	db := openEHuntPanelTestDB(t)
	seedEHuntPanelHosts(t, db)
	token := "owner-session-on-amz"
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO live_sessions (website_id, session_token, username, client_ip, fingerprint, expires_at, created_at, assigned_account_id) VALUES (1, ?, 'owner-user', '', '', ?, ?, 0)`, token, expires, expires); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "https://eht.amzpremiumsoftware.com/dashboard-v2", nil)
	req.Host = "eht.amzpremiumsoftware.com"
	req.AddCookie(&http.Cookie{Name: "ct_session", Value: token})
	if user, err := panelSessionUsername(req); err == nil {
		t.Fatalf("owner session opened AmzPremium EHunt as %q", user)
	}
}

func TestPanelSessionStaysOnItsOwnEHuntHost(t *testing.T) {
	db := openEHuntPanelTestDB(t)
	seedEHuntPanelHosts(t, db)
	token := "tanveer-session-token"
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO live_sessions (website_id, session_token, username, client_ip, fingerprint, expires_at, created_at, assigned_account_id) VALUES (2, ?, 'tanveer-user', '', '', ?, ?, 0)`, token, expires, expires); err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "https://eht.prideseotools.com/dashboard-v2", nil)
	req.Host = "eht.prideseotools.com"
	req.AddCookie(&http.Cookie{Name: "ct_session", Value: token})
	user, err := panelSessionUsername(req)
	if err != nil {
		t.Fatal(err)
	}
	if user != "tanveer-user" {
		t.Fatalf("user = %q", user)
	}
}

func openEHuntPanelTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/panel.db?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = db.Close()
		panelDBMu.Lock()
		panelDB = nil
		panelDBErr = nil
		panelDBMu.Unlock()
		panelSess.Range(func(key, _ any) bool {
			panelSess.Delete(key)
			return true
		})
	})
	if _, err := db.Exec(`CREATE TABLE websites (
		id INTEGER PRIMARY KEY,
		tool_id INTEGER NOT NULL,
		domain TEXT NOT NULL,
		session_duration INTEGER NOT NULL DEFAULT 30
	)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TABLE live_sessions (
		id INTEGER PRIMARY KEY,
		website_id INTEGER NOT NULL,
		session_token TEXT NOT NULL,
		username TEXT NOT NULL,
		client_ip TEXT NOT NULL DEFAULT '',
		fingerprint TEXT NOT NULL DEFAULT '',
		expires_at TEXT NOT NULL,
		created_at TEXT NOT NULL,
		assigned_account_id INTEGER NOT NULL DEFAULT 0
	)`); err != nil {
		t.Fatal(err)
	}
	panelDBMu.Lock()
	panelDB = db
	panelDBErr = nil
	panelDBMu.Unlock()
	panelSess.Range(func(key, _ any) bool {
		panelSess.Delete(key)
		return true
	})
	return db
}

func seedEHuntPanelHosts(t *testing.T, db *sql.DB) {
	t.Helper()
	if _, err := db.Exec(`INSERT INTO websites (id, tool_id, domain, session_duration) VALUES
		(1, 86, 'eht.upays.in', 30),
		(2, 86, 'eht.prideseotools.com', 30),
		(3, 86, 'eht.amzpremiumsoftware.com', 30)`); err != nil {
		t.Fatal(err)
	}
}
