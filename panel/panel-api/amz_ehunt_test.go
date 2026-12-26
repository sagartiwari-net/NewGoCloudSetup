package main

import "testing"

func TestEnsureAmzPremiumSoftwareSitesAddsEHunt(t *testing.T) {
	s, _ := openAutomationTestDB(t)
	if _, err := s.db.Exec(`INSERT INTO operators (username, password_hash, role, status) VALUES ('AmzPremiumToolz', 'x', 'reseller', 'active')`); err != nil {
		t.Fatal(err)
	}
	var toolID int
	if s.db.QueryRow(`SELECT id FROM tools WHERE name=?`, "EHunt").Scan(&toolID) != nil || toolID <= 0 {
		if _, err := s.db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES ('EHunt', 'commerce', '[]')`); err != nil {
			t.Fatal(err)
		}
	}

	ensureAmzPremiumSoftwareSites(s.db)
	ensureAmzPremiumSoftwareSites(s.db)

	var name, slug, product string
	if err := s.db.QueryRow(`SELECT name, COALESCE(access_slug, '') FROM websites WHERE domain='eht.amzpremiumsoftware.com'`).Scan(&name, &slug); err != nil {
		t.Fatal(err)
	}
	if name != "AmzPremium EHunt" {
		t.Fatalf("name = %s", name)
	}
	if slug != "amzeht" {
		t.Fatalf("slug = %s", slug)
	}
	if err := s.db.QueryRow(`SELECT p.product_ids_json FROM products p JOIN websites w ON w.id=p.website_id WHERE w.domain='eht.amzpremiumsoftware.com'`).Scan(&product); err != nil {
		t.Fatal(err)
	}
	if product != `["amzpremium"]` {
		t.Fatalf("product = %s", product)
	}
	var assigned, accounts int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM operator_websites ow JOIN operators o ON o.id=ow.operator_id JOIN websites w ON w.id=ow.website_id WHERE o.username='AmzPremiumToolz' AND w.domain='eht.amzpremiumsoftware.com'`).Scan(&assigned); err != nil {
		t.Fatal(err)
	}
	if assigned != 1 {
		t.Fatalf("AmzPremium assignment = %d", assigned)
	}
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts a JOIN websites w ON w.id=a.website_id WHERE w.domain='eht.amzpremiumsoftware.com'`).Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	if accounts != 0 {
		t.Fatalf("copied accounts = %d", accounts)
	}
}
