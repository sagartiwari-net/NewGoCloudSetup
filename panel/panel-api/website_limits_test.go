package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestEnsureCatalogLimitsDropsSeededMetersToolsDoNotUse(t *testing.T) {
	db := openLimitTestDB(t)
	ensureCatalogLimits(db)
	ensureCatalogLimits(db)

	assertToolLimits(t, db, "ImgUpscaler", `[]`)
	assertToolLimits(t, db, "Grammarly", `[]`)
	assertToolLimits(t, db, "Digen", `[]`)
	assertToolLimits(t, db, "Semrush", `[{"key":"credits","label":"Credits","reset_days":1}]`)
	assertToolLimits(t, db, "Ahrefs", `[{"key":"credits","label":"Credits","reset_days":1},{"key":"exports","label":"Exports","reset_days":7}]`)
	assertToolLimits(t, db, "Ahrefs with cache", `[{"key":"credits","label":"Credits","reset_days":1},{"key":"exports","label":"Exports","reset_days":7},{"key":"exports_daily","label":"Daily exports","reset_days":1}]`)
	assertToolLimits(t, db, "ChatGPT", `[{"key":"credits","label":"Credits","reset_days":1}]`)
	assertToolLimits(t, db, "Claude AI", `[{"key":"credits","label":"Credits","reset_days":1}]`)
	assertToolLimits(t, db, "WordHero", `[{"key":"words","label":"Words","reset_days":1},{"key":"images","label":"Images","reset_days":1}]`)
	assertToolLimits(t, db, "WriteHuman", `[{"key":"words","label":"Words","reset_days":1},{"key":"images","label":"Images","reset_days":1}]`)
	assertToolLimits(t, db, "HIX Bypass", `[{"key":"words","label":"Words","reset_days":1}]`)
	assertToolLimits(t, db, "Academi", `[{"key":"checks","label":"Checks","reset_days":1}]`)
	assertToolLimits(t, db, "Canva", `null`)
	assertToolLimits(t, db, "Envato", `[{"key":"download","label":"Download Limit","reset_days":1}]`)
	assertToolLimits(t, db, "My Tool", `[{"key":"credits","label":"Credits","reset_days":1}]`)

	assertWebsiteLimits(t, db, "mgps.test", `{}`)
	assertWebsiteLimits(t, db, "ddgn.test", `{}`)
	assertWebsiteLimits(t, db, "smrs.test", `{"credits":40,"per_min_limit":5}`)
	assertWebsiteLimits(t, db, "refs.test", `{"credits":100,"exports":20,"per_min_limit":8}`)
	assertWebsiteLimits(t, db, "neref.test", `{"credits":100,"exports":20,"exports_daily":10000}`)
	assertWebsiteLimits(t, db, "cgpt.test", `{"credits":100}`)
	assertWebsiteLimits(t, db, "wh.test", `{"images":50,"words":10000}`)
	assertWebsiteLimits(t, db, "cnva.test", `{}`)
	assertWebsiteLimits(t, db, "envt.test", `{"download":10}`)
	assertWebsiteLimits(t, db, "mine.test", `{"credits":7}`)

	var meters int
	if err := db.QueryRow(`SELECT COUNT(*) FROM user_meters WHERE "key"='credits' AND user_id IN (SELECT id FROM panel_users WHERE website_id=(SELECT id FROM websites WHERE domain='mgps.test'))`).Scan(&meters); err != nil {
		t.Fatal(err)
	}
	if meters != 0 {
		t.Fatalf("ImgUpscaler still has %d credit meters", meters)
	}
}

func TestSaveWebsiteDoesNotStoreLimitsTheToolDoesNotUse(t *testing.T) {
	db := openLimitTestDB(t)
	ensureCatalogLimits(db)
	s := &server{db: db}
	mux := http.NewServeMux()
	s.routes(mux)

	imgID, imgTool := websiteAndTool(t, db, "mgps.test")
	semrushID, semrushTool := websiteAndTool(t, db, "smrs.test")

	saved := limitCall(t, mux, "/api/websites", `{"id":`+strconv.Itoa(imgID)+`,"tool_id":`+strconv.Itoa(imgTool)+`,"name":"ImgUpscaler","domain":"mgps.test","secret_key":"secret","access_slug":"mgps","session_duration":30,"default_limits":{"credits":100,"per_min_limit":-1},"session_security_enabled":true}`)
	if saved.Code != 200 {
		t.Fatalf("img save status %d %s", saved.Code, saved.Body.String())
	}
	assertWebsiteLimits(t, db, "mgps.test", `{}`)

	saved = limitCall(t, mux, "/api/websites", `{"id":`+strconv.Itoa(semrushID)+`,"tool_id":`+strconv.Itoa(semrushTool)+`,"name":"Semrush","domain":"smrs.test","secret_key":"secret","access_slug":"smrs","session_duration":30,"default_limits":{"credits":40,"exports":20,"per_min_limit":5},"session_security_enabled":true}`)
	if saved.Code != 200 {
		t.Fatalf("semrush save status %d %s", saved.Code, saved.Body.String())
	}
	assertWebsiteLimits(t, db, "smrs.test", `{"credits":40,"per_min_limit":5}`)

	settings := limitCall(t, mux, "/api/websites/settings", `{"id":`+strconv.Itoa(imgID)+`,"session_duration":30,"default_limits":{"per_min_limit":3,"credits":9}}`)
	if settings.Code != 200 {
		t.Fatalf("img settings status %d %s", settings.Code, settings.Body.String())
	}
	assertWebsiteLimits(t, db, "mgps.test", `{}`)
}

func openLimitTestDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "panel.db")+"?_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	body, err := schemaFS.ReadFile("schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(string(body)); err != nil {
		t.Fatal(err)
	}
	rows := []struct {
		name, limits, domain, defaults string
	}{
		{"Canva", `null`, "cnva.test", `{"per_min_limit":-1}`},
		{"ImgUpscaler", `[{"key":"credits","label":"Credits","reset_days":1}]`, "mgps.test", `{"credits":100,"per_min_limit":-1}`},
		{"Digen", `[{"key":"credits","label":"Credits","reset_days":1}]`, "ddgn.test", `{"credits":100}`},
		{"Semrush", `[{"key":"credits","label":"Credits","reset_days":1},{"key":"exports","label":"Exports","reset_days":7},{"key":"per_min_limit","label":"Requests per minute","reset_days":0}]`, "smrs.test", `{"credits":40,"exports":20,"per_min_limit":5}`},
		{"Ahrefs", `[{"key":"credits","label":"Credits","reset_days":1},{"key":"exports","label":"Exports","reset_days":7}]`, "refs.test", `{"credits":100,"exports":20,"per_min_limit":8}`},
		{"Ahrefs with cache", `[{"key":"credits","label":"Credits","reset_days":1},{"key":"exports","label":"Exports","reset_days":7},{"key":"exports_daily","label":"Daily exports","reset_days":1}]`, "neref.test", `{"credits":100,"exports":20,"exports_daily":10000}`},
		{"ChatGPT", `[{"key":"credits","label":"Credits","reset_days":1}]`, "cgpt.test", `{"credits":100,"per_min_limit":-1}`},
		{"Claude AI", `[{"key":"credits","label":"Credits","reset_days":1}]`, "clud.test", `{"credits":100}`},
		{"Grammarly", `[{"key":"credits","label":"Credits","reset_days":1}]`, "grmm.test", `{"credits":100}`},
		{"HIX Bypass", `[]`, "hixb.test", `{"words":10000}`},
		{"Academi", `[]`, "acdm.test", `{"checks":20}`},
		{"WordHero", `[{"key":"credits","label":"Credits","reset_days":1}]`, "wh.test", `{"credits":100}`},
		{"WriteHuman", `[{"key":"words","label":"Words","reset_days":1},{"key":"images","label":"Images","reset_days":1}]`, "wrth.test", `{"words":10000,"images":50}`},
		{"Envato", `[{"key":"download","label":"Download Limit","reset_days":1}]`, "envt.test", `{"download":10,"per_min_limit":-1}`},
		{"My Tool", `[{"key":"credits","label":"Credits","reset_days":1}]`, "mine.test", `{"credits":7}`},
	}
	for _, row := range rows {
		res, err := db.Exec(`INSERT INTO tools (name, category, limits_json) VALUES (?, 'tools', ?)`, row.name, row.limits)
		if err != nil {
			t.Fatal(err)
		}
		toolID, _ := res.LastInsertId()
		if _, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug) VALUES (?, ?, ?, 'secret', 30, ?, 1, ?)`, toolID, row.name, row.domain, row.defaults, row.domain); err != nil {
			t.Fatal(err)
		}
	}
	var imgWebsite int
	if err := db.QueryRow(`SELECT id FROM websites WHERE domain='mgps.test'`).Scan(&imgWebsite); err != nil {
		t.Fatal(err)
	}
	res, err := db.Exec(`INSERT INTO panel_users (website_id, username, status) VALUES (?, 'u', 'active')`, imgWebsite)
	if err != nil {
		t.Fatal(err)
	}
	userID, _ := res.LastInsertId()
	if _, err := db.Exec(`INSERT INTO user_meters (user_id, "key", label, reset_days, used, "limit", is_custom) VALUES (?, 'credits', 'Credits', 1, 0, 100, 0)`, userID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO operators (username, password_hash, role, status) VALUES ('master', 'x', 'master', 'active')`); err != nil {
		t.Fatal(err)
	}
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if _, err := db.Exec(`INSERT INTO admin_sessions (token, operator_id, expires_at) VALUES ('limit-test', 1, ?)`, expires); err != nil {
		t.Fatal(err)
	}
	return db
}

func websiteAndTool(t *testing.T, db *sql.DB, domain string) (int, int) {
	t.Helper()
	var websiteID, toolID int
	if err := db.QueryRow(`SELECT id, tool_id FROM websites WHERE domain=?`, domain).Scan(&websiteID, &toolID); err != nil {
		t.Fatal(err)
	}
	return websiteID, toolID
}

func assertToolLimits(t *testing.T, db *sql.DB, name, want string) {
	t.Helper()
	var got string
	if err := db.QueryRow(`SELECT COALESCE(limits_json, 'null') FROM tools WHERE name=?`, name).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if normalizeJSON(got) != normalizeJSON(want) {
		t.Fatalf("%s limits = %s, want %s", name, got, want)
	}
}

func assertWebsiteLimits(t *testing.T, db *sql.DB, domain, want string) {
	t.Helper()
	var got string
	if err := db.QueryRow(`SELECT COALESCE(default_limits_json, '{}') FROM websites WHERE domain=?`, domain).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if normalizeJSON(got) != normalizeJSON(want) {
		t.Fatalf("%s defaults = %s, want %s", domain, got, want)
	}
}

func normalizeJSON(raw string) string {
	var value any
	if json.Unmarshal([]byte(raw), &value) != nil {
		return raw
	}
	encoded, _ := json.Marshal(value)
	return string(encoded)
}

func limitCall(t *testing.T, handler http.Handler, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(body))
	req.Header.Set("Authorization", "Bearer limit-test")
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}
