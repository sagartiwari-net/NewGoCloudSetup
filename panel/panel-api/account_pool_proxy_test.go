package main

import (
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

// Auto-Pool accounts of other tools do not log in anywhere, so these tests use
// one and never reach Semrush.
func TestPoolProxyOnlyFromTheOwner(t *testing.T) {
	s, mux := openAutomationTestDB(t)
	ensureAccountPoolTable(s.db, false)
	siteA, siteB, siteOwn := myAutomationSite(t, s, "pool-a", "auto_pool"), myAutomationSite(t, s, "pool-b", "auto_pool"), myAutomationSite(t, s, "pool-own", "auto_pool")
	a, b := myAutomationSeller(t, s, "seller-a", siteA), myAutomationSeller(t, s, "seller-b", siteB)
	opID := func(name string) (id int) {
		_ = s.db.QueryRow(`SELECT id FROM operators WHERE username=?`, name).Scan(&id)
		return
	}
	res, err := s.db.Exec(`INSERT INTO operators (username, password_hash, role, status) VALUES ('boss','x','master','active')`)
	if err != nil {
		t.Fatal(err)
	}
	bossID, _ := res.LastInsertId()
	if _, err := s.db.Exec(`INSERT INTO admin_sessions (token, operator_id, expires_at) VALUES ('boss-token',?,?)`, bossID, time.Now().Add(time.Hour).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	addProxy := func(name, host, status string, owner int) int {
		res, err := s.db.Exec(`INSERT INTO proxies (name, proxy_type, endpoint, status, created_at, operator_id) VALUES (?,'HTTP',?,?,'',?)`,
			name, "http://login:hidden-pass@"+host+":8080", status, owner)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := res.LastInsertId()
		return int(id)
	}
	pA, pOff := addProxy("proxy-a", "10.0.0.1", "active", opID("seller-a")), addProxy("proxy-off", "10.0.0.2", "inactive", opID("seller-a"))
	pB, pOwn := addProxy("proxy-b", "10.0.0.3", "active", opID("seller-b")), addProxy("proxy-own", "10.0.0.4", "active", 0)
	call := func(method, path, body, token string, want int) string {
		t.Helper()
		rec := callAuth(t, mux, method, path, body, token)
		if rec.Code != want {
			t.Fatalf("%s %s %s = %d, want %d: %s", method, path, body, rec.Code, want, rec.Body.String())
		}
		return rec.Body.String()
	}
	shows := func(got string, yes, no []string) {
		t.Helper()
		for _, v := range yes {
			if !strings.Contains(got, v) {
				t.Fatalf("missing %q in %s", v, got)
			}
		}
		for _, v := range append(no, "hidden-pass") {
			if strings.Contains(got, v) {
				t.Fatalf("%q leaked in %s", v, got)
			}
		}
	}
	shows(call("GET", "/api/account-pool/options", "", a, 200), []string{"proxy-a (10.0.0.1:8080)"}, []string{"proxy-b", "proxy-own", "proxy-off"})
	shows(call("GET", "/api/account-pool/options", "", b, 200), []string{"proxy-b"}, []string{"proxy-a", "proxy-own"})

	add := func(site, proxy int) string {
		return fmt.Sprintf(`{"website_id":%d,"tool_name":"other","email":"x","password":"y","proxy_id":%d}`, site, proxy)
	}
	bulk := func(site, proxy int) string {
		return fmt.Sprintf(`{"website_id":%d,"tool_name":"other","lines":"m:n","proxy_id":%d}`, site, proxy)
	}
	for _, refused := range []int{pB, pOwn, 9999} {
		call(http.MethodPost, "/api/account-pool", add(siteA, refused), a, 403)
		call(http.MethodPost, "/api/account-pool/bulk", bulk(siteA, refused), a, 403)
	}
	call(http.MethodPost, "/api/account-pool", add(siteA, pOff), a, 400)
	call(http.MethodPost, "/api/account-pool", fmt.Sprintf(`{"website_id":%d,"tool_name":"other","email":"x","password":"y","proxy":"1.2.3.4:80"}`, siteA), a, 400)
	// The master sees and may use everybody's, with the reseller's name on it.
	shows(call("GET", "/api/account-pool/options", "", "boss-token", 200), []string{"proxy-a", "proxy-b", "proxy-own", `"owner":"seller-a"`}, []string{"proxy-off"})
	call(http.MethodPost, "/api/account-pool", add(siteB, pOwn), "boss-token", 200)
	// The reseller is not told which proxy the master put there.
	shows(call("GET", "/api/account-pool", "", b, 200), []string{`"proxy_id":-1`}, []string{"proxy-own", "10.0.0.4"})
	call(http.MethodPost, "/api/account-pool", add(siteOwn, pOwn), "boss-token", 200)

	call(http.MethodPost, "/api/account-pool", add(siteA, 0), a, 200)
	call(http.MethodPost, "/api/account-pool/bulk", bulk(siteA, pA), a, 200)
	var first, second int
	_ = s.db.QueryRow(`SELECT MIN(id), MAX(id) FROM account_pool WHERE website_id=?`, siteA).Scan(&first, &second)
	saved := func(id int) (proxy, status string) {
		_ = s.db.QueryRow(`SELECT proxy, status FROM account_pool WHERE id=?`, id).Scan(&proxy, &status)
		return
	}
	endpointA := "http://login:hidden-pass@10.0.0.1:8080"
	if p, _ := saved(second); p != endpointA {
		t.Fatalf("bulk proxy = %q", p)
	}
	// Changing the proxy leaves an active account active.
	_, _ = s.db.Exec(`UPDATE account_pool SET status='active' WHERE id=?`, first)
	path := fmt.Sprintf("/api/account-pool/%d/proxy", first)
	call(http.MethodPost, path, fmt.Sprintf(`{"proxy_id":%d}`, pB), a, 403)
	call(http.MethodPost, path, fmt.Sprintf(`{"proxy_id":%d}`, pB), b, 404)
	call(http.MethodPost, path, `{}`, a, 400)
	call(http.MethodPost, path, fmt.Sprintf(`{"proxy_id":%d}`, pA), a, 200)
	if p, st := saved(first); p != endpointA || st != "active" {
		t.Fatalf("after change: %q %q", p, st)
	}
	shows(call("GET", "/api/account-pool", "", a, 200), []string{fmt.Sprintf(`"proxy_id":%d`, pA)}, nil)

	// A new address in Proxy Manager reaches the accounts that use it, and a
	// same-looking proxy elsewhere is left alone.
	_, _ = s.db.Exec(`UPDATE account_pool SET proxy=? WHERE website_id=?`, endpointA, siteOwn)
	call(http.MethodPost, "/api/proxies", fmt.Sprintf(`{"id":%d,"name":"proxy-a","proxy_type":"HTTP","endpoint":"10.0.0.9:9090","status":"active"}`, pA), a, 200)
	if p, _ := saved(first); p != "http://10.0.0.9:9090" {
		t.Fatalf("edited proxy not followed: %q", p)
	}
	shows(call("GET", "/api/account-pool", "", "boss-token", 200), []string{`"proxy_id":-1`}, nil)
	call(http.MethodPost, path, `{"proxy_id":0}`, a, 200)
	if p, _ := saved(first); p != "" {
		t.Fatalf("proxy not removed: %q", p)
	}
}
