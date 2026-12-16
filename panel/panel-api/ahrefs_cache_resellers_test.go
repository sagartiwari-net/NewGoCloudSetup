package main

import (
	"fmt"
	"path/filepath"
	"testing"
)

func TestAhrefsCacheResellers(t *testing.T) {
	t.Setenv("GT4RENTS_MYSQL_PASSWORD", "")
	db := openDB(filepath.Join(t.TempDir(), "panel.db"))
	t.Cleanup(func() { _ = db.Close() })
	dump := func(domains ...string) string {
		out := ""
		for _, d := range domains {
			var id, tool int
			var name, secret, limits, slug string
			if err := db.QueryRow(`SELECT id, tool_id, name, secret_key, default_limits_json, access_slug FROM websites WHERE domain=?`, d).
				Scan(&id, &tool, &name, &secret, &limits, &slug); err != nil {
				t.Fatal(d, err)
			}
			out += fmt.Sprint(id, tool, name, secret, limits, slug,
				idList(db, `SELECT operator_id FROM operator_websites WHERE website_id=?`, id),
				idList(db, `SELECT id FROM products WHERE website_id=?`, id), "\n")
		}
		return out
	}
	added := []string{"neref.prideseotools.com", "neref.t4toolz.com"}
	fresh := dump(added...)
	var tanveerSites int
	_ = db.QueryRow(`SELECT COUNT(*) FROM operator_websites o JOIN websites w ON w.id=o.website_id JOIN operators p ON p.id=o.operator_id
		WHERE p.username='Tanveer' AND w.domain='neref.prideseotools.com'`).Scan(&tanveerSites)
	if tanveerSites != 1 {
		t.Fatal("Tanveer not assigned", fresh)
	}
	// settings the admin made on live rows must survive a panel-api restart
	old := []string{"neref.upays.in", "neref.toolwaly.com", "refs.prideseotools.com", "ah2.t4toolz.com"}
	for _, d := range append(append([]string{}, old...), added...) {
		if _, err := db.Exec(`UPDATE websites SET default_limits_json='{"credits":7}', name=name||' x' WHERE domain=?`, d); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO products (website_id, product_name, product_ids_json) SELECT id, 'p', '["99"]' FROM websites WHERE domain=? AND id NOT IN (SELECT website_id FROM products)`, d); err != nil {
			t.Fatal(err)
		}
	}
	edited := dump(added...)
	before := dump(old[:2]...)
	ensureToolWalySites(db)
	ensureAhrefsCacheTool(db)
	ensureAhrefsCacheResellers(db)
	if got := dump(added...); got != edited {
		t.Fatalf("new sites changed on restart:\n%s%s", edited, got)
	}
	if got := dump(old[:2]...); got != before {
		t.Fatalf("existing cache sites changed:\n%s%s", before, got)
	}
	t.Log("\n" + fresh)
}
