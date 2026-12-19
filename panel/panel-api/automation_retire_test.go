package main

import "testing"

func TestRetireUnusedAutomationJobsRemovesOnlyNamedJobs(t *testing.T) {
	s, _ := openAutomationTestDB(t)
	now := "2026-12-19T00:00:00Z"
	insert := func(name, provider, kind string) {
		t.Helper()
		if _, err := s.db.Exec(`INSERT INTO automation_jobs (name, provider, credential_id, target_website_id, target_account_id, interval_minutes, enabled, run_requested, next_run_at, last_run_at, last_result, last_reason, created_at, updated_at, job_kind)
			VALUES (?,?,1,0,0,20,1,0,?,'','','',?,?,?)`, name, provider, now, now, now, kind); err != nil {
			t.Fatal(err)
		}
	}
	insert("AmzToolsConsultant Home", "amztoolsconsultant", "session")
	insert("Azad Home", "azad", "session")
	insert("Azad Semrush Pool", "azad", "tool")
	insert("Azad Grammarly", "azad", "tool")
	insert("Nox Semrush Pool", "noxtools", "tool")
	insert("Nox Site Audit Pool", "noxtools", "tool")
	insert("NoxTools Home", "noxtools", "session")
	insert("NoxTools Semrush 1", "noxtools", "tool")
	insert("NoxTools Semrush 2", "noxtools", "tool")
	insert("NoxTools Site Audit 2", "noxtools", "tool")
	insert("Markhor Home", "markhor", "session")
	insert("Markhor Grammarly", "markhor", "tool")
	insert("RankyTools Home", "rankytools", "session")
	insert("Seoshope Home", "seoshope", "session")
	insert("Seoshope Semrush Pool", "seoshope", "tool")
	insert("Toolbaazar Home", "toolbaazar", "session")
	insert("5StarSeoTools Home", "5starseotools", "session")

	retireUnusedAutomationJobs(s.db)

	rows, err := s.db.Query(`SELECT name FROM automation_jobs ORDER BY name`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		got[name] = true
	}
	for _, name := range []string{
		"AmzToolsConsultant Home", "Azad Home", "Azad Semrush Pool",
		"Nox Semrush Pool", "Nox Site Audit Pool",
		"Markhor Grammarly", "Seoshope Home", "Seoshope Semrush Pool",
	} {
		if !got[name] {
			t.Fatalf("expected to keep %q, got %v", name, got)
		}
	}
	for _, name := range []string{
		"Azad Grammarly", "NoxTools Home", "NoxTools Semrush 1",
		"NoxTools Semrush 2", "NoxTools Site Audit 2",
		"Markhor Home", "RankyTools Home", "Toolbaazar Home", "5StarSeoTools Home",
	} {
		if got[name] {
			t.Fatalf("expected to retire %q, got %v", name, got)
		}
	}
}
