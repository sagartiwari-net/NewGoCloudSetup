package main

import "testing"

func TestEnsurePrideSeoToolsToolsAddsOwnWebsites(t *testing.T) {
	s, _ := openAutomationTestDB(t)
	if _, err := s.db.Exec(`INSERT INTO operators (username, password_hash, role, status) VALUES ('Tanveer', 'x', 'reseller', 'active')`); err != nil {
		t.Fatal(err)
	}
	tools := []string{"Academi", "AnswerThePublic", "Canva", "ChatGPT", "ClosersCopy", "Coursera", "EHunt", "Envato", "Grammarly", "Helium 10", "Jasper", "Jungle Scout", "Leonardo", "Placeit", "Prezi", "QuillBot", "Scite", "SellerAmp", "Sell The Trend", "SeoSite Checkup", "Similarweb", "SpyFu", "Storybase", "TradingView", "Ubersuggest", "Udemy", "WordHero", "Wordtune", "WriteHuman", "Zik Analytics"}
	for _, name := range tools {
		var id int
		if s.db.QueryRow(`SELECT id FROM tools WHERE name=?`, name).Scan(&id) == nil && id > 0 {
			continue
		}
		if _, err := s.db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?, 'seo', '[]')`, name); err != nil {
			t.Fatal(err)
		}
	}

	ensurePrideSeoToolsTools(s.db)
	ensurePrideSeoToolsTools(s.db)

	var n int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM websites WHERE domain LIKE '%.prideseotools.com' AND domain NOT IN ('refs.prideseotools.com','neref.prideseotools.com','smrspro.prideseotools.com')`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	if n != 30 {
		t.Fatalf("websites = %d", n)
	}
	var ehuntSlug, ehuntProduct string
	if err := s.db.QueryRow(`SELECT COALESCE(access_slug, '') FROM websites WHERE domain='eht.prideseotools.com'`).Scan(&ehuntSlug); err != nil {
		t.Fatal(err)
	}
	if ehuntSlug != "pdeht" {
		t.Fatalf("ehunt slug = %s", ehuntSlug)
	}
	if err := s.db.QueryRow(`SELECT p.product_ids_json FROM products p JOIN websites w ON w.id=p.website_id WHERE w.domain='eht.prideseotools.com'`).Scan(&ehuntProduct); err != nil {
		t.Fatal(err)
	}
	if ehuntProduct != `["prideseotools"]` {
		t.Fatalf("ehunt product = %s", ehuntProduct)
	}
	for _, domain := range []string{"cgpt.prideseotools.com", "pprz.prideseotools.com", "acdm.prideseotools.com"} {
		var product string
		if err := s.db.QueryRow(`SELECT p.product_ids_json FROM products p JOIN websites w ON w.id=p.website_id WHERE w.domain=?`, domain).Scan(&product); err != nil {
			t.Fatal(domain, err)
		}
		if product != `["5"]` {
			t.Fatalf("%s product = %s", domain, product)
		}
	}
	for domain, slug := range map[string]string{
		"wh.prideseotools.com":   "pdwh",
		"ssct.prideseotools.com": "pdssct",
		"clsr.prideseotools.com": "pdclsr",
		"wrdt.prideseotools.com": "pdwrdt",
	} {
		var got string
		var mapped int
		if err := s.db.QueryRow(`SELECT COALESCE(w.access_slug, ''), (SELECT COUNT(*) FROM accounts a WHERE a.website_id=w.id) FROM websites w WHERE w.domain=?`, domain).Scan(&got, &mapped); err != nil {
			t.Fatal(domain, err)
		}
		if got != slug || mapped != 0 {
			t.Fatalf("%s slug = %s, copied accounts = %d", domain, got, mapped)
		}
	}
	var accounts int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts a JOIN websites w ON w.id=a.website_id WHERE w.domain='cnva.prideseotools.com'`).Scan(&accounts); err != nil {
		t.Fatal(err)
	}
	if accounts != 0 {
		t.Fatalf("copied accounts = %d", accounts)
	}
	var assigned int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM operator_websites ow JOIN operators o ON o.id=ow.operator_id JOIN websites w ON w.id=ow.website_id WHERE o.username='Tanveer' AND w.domain LIKE '%.prideseotools.com' AND w.domain NOT IN ('refs.prideseotools.com','neref.prideseotools.com','smrspro.prideseotools.com')`).Scan(&assigned); err != nil {
		t.Fatal(err)
	}
	if assigned != 30 {
		t.Fatalf("Tanveer assignments = %d", assigned)
	}
	var ehuntAccounts int
	if err := s.db.QueryRow(`SELECT COUNT(*) FROM accounts a JOIN websites w ON w.id=a.website_id WHERE w.domain='eht.prideseotools.com'`).Scan(&ehuntAccounts); err != nil {
		t.Fatal(err)
	}
	if ehuntAccounts != 0 {
		t.Fatalf("ehunt copied accounts = %d", ehuntAccounts)
	}
}
