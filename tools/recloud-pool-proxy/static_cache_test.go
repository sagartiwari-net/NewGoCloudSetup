package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestStaticCacheablePath(t *testing.T) {
	if !isStaticCacheablePath("/static/app.abc123.js") {
		t.Fatal("js")
	}
	if !isStaticCacheablePath("/assets/theme.css?v=1") {
		t.Fatal("css with query")
	}
	if isStaticCacheablePath("/api/user.json") {
		t.Fatal("api must not cache")
	}
	if isStaticCacheablePath("/analytics/overview/") {
		t.Fatal("html path must not cache")
	}
	if isStaticCacheablePath("/__rcp_status") {
		t.Fatal("control path")
	}
}

func TestStaticCacheKeyIgnoresDocuments(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/static/app.js", nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	if staticCacheKey(req) != "" {
		t.Fatal("document nav must not use static cache key")
	}
	req2 := httptest.NewRequest(http.MethodGet, "/static/app.js", nil)
	req2.Header.Set("Accept", "*/*")
	if staticCacheKey(req2) != "/static/app.js" {
		t.Fatalf("got %q", staticCacheKey(req2))
	}
}

func TestStaticCacheRoundTrip(t *testing.T) {
	dir := t.TempDir()
	old := staticCacheDir
	staticCacheDir = dir
	defer func() { staticCacheDir = old }()

	key := "/cdn/chunk-abc.js"
	body := []byte("console.log(1)")
	storeStaticCache(key, 200, "application/javascript", body)

	bodyPath, metaPath := staticCacheFilePath(key)
	if _, err := os.Stat(bodyPath); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(metaPath); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	if !serveStaticDisk(rec, key) {
		t.Fatal("expected HIT")
	}
	if rec.Code != 200 || rec.Body.String() != string(body) {
		t.Fatalf("code=%d body=%q", rec.Code, rec.Body.String())
	}
	if cc := rec.Header().Get("Cache-Control"); cc != staticBrowserCC {
		t.Fatalf("cache-control %q", cc)
	}
	// Key is path-only — no slot id in filename.
	sumName := filepath.Base(bodyPath)
	if sumName == "" || len(sumName) != 64 {
		t.Fatalf("expected sha256 hex name, got %q", sumName)
	}
}
