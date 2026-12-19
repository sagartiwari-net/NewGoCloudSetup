package main

import "testing"

func TestEnsureSeoshopeKeepsEditedCredential(t *testing.T) {
	s, _ := openAutomationTestDB(t)
	now := "2026-12-19T00:00:00Z"
	if _, err := s.db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, kind, access_slug)
		VALUES (1, 'Semrush Recloud Pool', 'smrsrcp.example', 'secret', 30, '{}', 1, 'recloud_pool', 'smrsrcp')`); err != nil {
		t.Fatal(err)
	}
	enc, err := encryptAutomation("edited-pass")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO automation_credentials (name, provider, username, password_enc, created_at, updated_at)
		VALUES ('Seoshope Main', 'seoshope', 'edited-user', ?, ?, ?)`, enc, now, now); err != nil {
		t.Fatal(err)
	}

	ensureSeoshopeRecloudPoolJob(s.db)

	var username, passwordEnc string
	if err := s.db.QueryRow(`SELECT username, password_enc FROM automation_credentials WHERE provider='seoshope' ORDER BY id LIMIT 1`).
		Scan(&username, &passwordEnc); err != nil {
		t.Fatal(err)
	}
	if username != "edited-user" {
		t.Fatalf("username overwritten: %q", username)
	}
	plain, err := decryptAutomation(passwordEnc)
	if err != nil {
		t.Fatal(err)
	}
	if plain != "edited-pass" {
		t.Fatal("password overwritten")
	}
}
