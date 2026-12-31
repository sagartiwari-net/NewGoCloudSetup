package main

import (
	"path/filepath"
	"testing"
)

func TestStartupAddsAcademiAndHixBypassOnce(t *testing.T) {
	t.Setenv("GT4RENTS_MYSQL_PASSWORD", "")
	db := openDB(filepath.Join(t.TempDir(), "panel.db"))
	defer db.Close()
	ensureAcademi(db) // a restart must not add them twice
	ensureHixBypass(db)
	count := func(name string) (n int) {
		_ = db.QueryRow(`SELECT COUNT(*) FROM websites WHERE name=?`, name).Scan(&n)
		return n
	}
	for _, name := range []string{"Academi", "HIX Bypass"} {
		if n := count(name); n != 1 {
			t.Errorf("%s websites = %d", name, n)
		}
	}
}
