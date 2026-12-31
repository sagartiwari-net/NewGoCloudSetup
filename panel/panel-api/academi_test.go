package main

import (
	"path/filepath"
	"testing"
)

func TestStartupAddsAcademiButNotHixBypass(t *testing.T) {
	t.Setenv("GT4RENTS_MYSQL_PASSWORD", "")
	db := openDB(filepath.Join(t.TempDir(), "panel.db"))
	defer db.Close()
	ensureAcademi(db) // a restart must not add it twice
	count := func(name string) (n int) {
		_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name=?`, name).Scan(&n)
		return n
	}
	if n := count("Academi"); n != 1 {
		t.Errorf("Academi websites = %d", n)
	}
	if count("HIX Bypass") != 0 {
		t.Error("HIX Bypass is on hold and must not appear in the live panel")
	}
}
