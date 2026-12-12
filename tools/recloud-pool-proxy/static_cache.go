package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Shared Semrush/static asset cache for the whole recloud pool.
// Keyed by browser RequestURI only (never by slot / upstream host), so adding or
// removing a provider website does not bust assets that other servers already
// fetched. HTML and JSON stay uncached.

const (
	staticCacheTTL   = 72 * time.Hour
	staticCacheMax   = 20 << 20 // 20MB
	staticFlightWait = 45 * time.Second
	staticBrowserCC  = "public, max-age=31536000, immutable"
)

// staticCacheDir is the on-disk store. Tests point it at a temp directory.
var staticCacheDir = "cdn-cache"

type staticCacheMeta struct {
	ContentType string `json:"content_type"`
	Status      int    `json:"status"`
}

type staticFlight struct {
	done chan struct{}
}

var staticFlights sync.Map

func initStaticCache() {
	if err := os.MkdirAll(staticCacheDir, 0o755); err != nil {
		log.Printf("[RCP_CACHE] mkdir failed: %v", err)
		return
	}
	wd, _ := os.Getwd()
	log.Printf("[RCP_CACHE] ready dir=%s/%s", wd, staticCacheDir)
	go func() {
		for {
			time.Sleep(30 * time.Minute)
			sweepStaticCache()
		}
	}()
}

func isStaticCacheablePath(path string) bool {
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	lower := strings.ToLower(path)
	if lower == "" || lower == "/" {
		return false
	}
	// Never cache APIs / auth / pool control surfaces.
	for _, bad := range []string{
		"/api/", "/graphql", "/ajax/", "/__rcp_", "/login", "/logout",
		"/sso/", "/member/", "/amember/", "/protect/",
	} {
		if strings.Contains(lower, bad) {
			return false
		}
	}
	for _, ext := range []string{
		".js", ".mjs", ".css", ".map",
		".woff", ".woff2", ".ttf", ".otf", ".eot",
		".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp", ".avif",
		".wasm",
	} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func isStaticCacheableContentType(ct string) bool {
	low := strings.ToLower(ct)
	if low == "" || strings.Contains(low, "text/html") || strings.Contains(low, "application/json") {
		return false
	}
	for _, ok := range []string{
		"javascript", "text/css", "font/", "image/",
		"application/wasm", "application/octet-stream",
	} {
		if strings.Contains(low, ok) {
			return true
		}
	}
	return false
}

func staticCacheKey(r *http.Request) string {
	if r == nil || (r.Method != http.MethodGet && r.Method != http.MethodHead) {
		return ""
	}
	if isDocumentNav(r) {
		return ""
	}
	if !isStaticCacheablePath(r.URL.Path) {
		return ""
	}
	return r.URL.RequestURI()
}

func staticCacheFilePath(key string) (bodyPath, metaPath string) {
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:])
	return filepath.Join(staticCacheDir, name), filepath.Join(staticCacheDir, name+".meta")
}

func joinStaticFlight(key string) (leader bool, done <-chan struct{}) {
	flight := &staticFlight{done: make(chan struct{})}
	actual, loaded := staticFlights.LoadOrStore(key, flight)
	if loaded {
		return false, actual.(*staticFlight).done
	}
	return true, flight.done
}

func completeStaticFlight(key string) {
	if key == "" {
		return
	}
	if value, ok := staticFlights.LoadAndDelete(key); ok {
		close(value.(*staticFlight).done)
	}
}

func trimStaticKey(key string) string {
	if len(key) > 120 {
		return key[:120] + "…"
	}
	return key
}

// tryServeStaticCache serves a shared disk asset without touching any pool slot.
// On miss it coordinates singleflight: leader returns (false, key) and must
// eventually call storeStaticCache / completeStaticFlight; waiters block briefly.
func tryServeStaticCache(w http.ResponseWriter, r *http.Request) (served bool, cacheKey string, leader bool) {
	key := staticCacheKey(r)
	if key == "" {
		return false, "", false
	}
	if serveStaticDisk(w, key) {
		return true, key, false
	}
	isLeader, done := joinStaticFlight(key)
	if isLeader {
		return false, key, true
	}
	select {
	case <-done:
	case <-time.After(staticFlightWait):
		log.Printf("[RCP_CACHE] WAIT timeout key=%s", trimStaticKey(key))
	}
	if serveStaticDisk(w, key) {
		return true, key, false
	}
	return false, key, false
}

func serveStaticDisk(w http.ResponseWriter, key string) bool {
	bodyPath, metaPath := staticCacheFilePath(key)
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		return false
	}
	var meta staticCacheMeta
	if json.Unmarshal(metaBytes, &meta) != nil {
		return false
	}
	file, err := os.Open(bodyPath)
	if err != nil {
		return false
	}
	defer file.Close()
	now := time.Now()
	_ = os.Chtimes(bodyPath, now, now)
	_ = os.Chtimes(metaPath, now, now)
	if meta.ContentType != "" {
		w.Header().Set("Content-Type", meta.ContentType)
	}
	w.Header().Set("Cache-Control", staticBrowserCC)
	w.Header().Del("Pragma")
	w.Header().Del("Expires")
	w.Header().Set("X-Proxy-Cache", "HIT")
	w.Header().Set("X-Recloud-Pool-Cache", "disk")
	if meta.Status == 0 {
		meta.Status = http.StatusOK
	}
	w.WriteHeader(meta.Status)
	n, _ := io.Copy(w, file)
	log.Printf("[RCP_CACHE] HIT %s (%d bytes)", trimStaticKey(key), n)
	return true
}

func storeStaticCache(key string, status int, contentType string, body []byte) {
	if key == "" {
		return
	}
	if status != http.StatusOK {
		return
	}
	if len(body) == 0 || len(body) > staticCacheMax {
		return
	}
	if !isStaticCacheableContentType(contentType) && !isStaticCacheablePath(strings.SplitN(key, "?", 2)[0]) {
		return
	}
	if strings.Contains(strings.ToLower(contentType), "text/html") || strings.Contains(strings.ToLower(contentType), "application/json") {
		return
	}
	if err := os.MkdirAll(staticCacheDir, 0o755); err != nil {
		log.Printf("[RCP_CACHE] STORE mkdir failed: %v", err)
		return
	}
	bodyPath, metaPath := staticCacheFilePath(key)
	tmp := bodyPath + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		log.Printf("[RCP_CACHE] STORE write failed: %v key=%s", err, trimStaticKey(key))
		return
	}
	if err := os.Rename(tmp, bodyPath); err != nil {
		_ = os.Remove(tmp)
		log.Printf("[RCP_CACHE] STORE rename failed: %v key=%s", err, trimStaticKey(key))
		return
	}
	meta, _ := json.Marshal(staticCacheMeta{ContentType: contentType, Status: status})
	_ = os.WriteFile(metaPath, meta, 0o644)
	log.Printf("[RCP_CACHE] STORE %s (%d bytes)", trimStaticKey(key), len(body))
}

func setStaticBrowserCacheHeaders(w http.ResponseWriter, path, contentType string) {
	if !isStaticCacheablePath(path) && !isStaticCacheableContentType(contentType) {
		return
	}
	if strings.Contains(strings.ToLower(contentType), "text/html") || strings.Contains(strings.ToLower(contentType), "application/json") {
		return
	}
	w.Header().Set("Cache-Control", staticBrowserCC)
	w.Header().Del("Pragma")
	w.Header().Del("Expires")
	w.Header().Set("X-Proxy-Cache", "MISS")
}

func sweepStaticCache() {
	entries, err := os.ReadDir(staticCacheDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-staticCacheTTL)
	removed := 0
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(staticCacheDir, entry.Name()))
		removed++
	}
	if removed > 0 {
		log.Printf("[RCP_CACHE] swept %d stale files", removed)
	}
}
