package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	cdnCacheDir = "cdn-cache"
	cdnCacheTTL = 72 * time.Hour
	cdnCacheMax = 20 << 20 // 20MB
)

type cdnMeta struct {
	ContentType string `json:"content_type"`
	Status      int    `json:"status"`
}

type cdnFlight struct {
	done chan struct{}
}

var cdnFlights sync.Map

func jungleSafeExt(path string) bool {
	lower := strings.ToLower(path)
	for _, ext := range []string{
		".js", ".css", ".mjs", ".woff", ".woff2", ".ttf", ".eot", ".otf",
		".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp", ".avif",
		".wasm", ".map",
	} {
		if strings.HasSuffix(lower, ext) {
			return true
		}
	}
	return false
}

func jungleHostDenied(raw string) bool {
	h := strings.ToLower(strings.TrimSpace(raw))
	h = strings.TrimPrefix(h, "https://")
	h = strings.TrimPrefix(h, "http://")
	h = strings.Split(h, "/")[0]
	if h == "" {
		return true
	}
	// API + DataDome — never disk-cache.
	if strings.HasPrefix(h, "api.") || strings.Contains(h, "api.junglescout") {
		return true
	}
	if h == "dd.junglescout.com" || strings.HasPrefix(h, "dd.") {
		return true
	}
	return false
}

func jungleURLHost(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	return u.Host
}

func jungleCDNHostForPath(path string) (host string, ok bool) {
	cfg := loadConfig()
	if strings.HasPrefix(path, "/static/") {
		if h := jungleURLHost(cfg.TargetURL); h != "" {
			return h, true
		}
		return "members.junglescout.com", true
	}
	if strings.HasPrefix(path, "/cdn-proxy/") {
		if h := jungleURLHost(cfg.CDNURL); h != "" {
			return h, true
		}
		if h := jungleURLHost(cfg.TargetURL); h != "" {
			return h, true
		}
		return "members.junglescout.com", true
	}
	if strings.HasPrefix(path, "/extra-cdn-") {
		rest := strings.TrimPrefix(path, "/extra-cdn-")
		idxStr := ""
		for i := 0; i < len(rest); i++ {
			if rest[i] >= '0' && rest[i] <= '9' {
				idxStr += string(rest[i])
			} else {
				break
			}
		}
		idx, err := strconv.Atoi(idxStr)
		if err != nil || idx < 0 || idx >= len(cfg.ExtraCDNDomains) {
			return "", false
		}
		h := strings.TrimPrefix(strings.TrimPrefix(cfg.ExtraCDNDomains[idx], "https://"), "http://")
		return strings.Split(h, "/")[0], true
	}
	return "", false
}

func isJungleCDNPath(path string) bool {
	if i := strings.Index(path, "?"); i >= 0 {
		path = path[:i]
	}
	if !strings.HasPrefix(path, "/static/") &&
		!strings.HasPrefix(path, "/cdn-proxy/") &&
		!strings.HasPrefix(path, "/extra-cdn-") {
		return false
	}
	host, ok := jungleCDNHostForPath(path)
	if !ok || jungleHostDenied(host) {
		return false
	}
	return jungleSafeExt(path)
}

func cdnCacheKey(r *http.Request) string {
	if r == nil || r.Method != http.MethodGet {
		return ""
	}
	if isJungleCDNPath(r.URL.Path) {
		// The stored JS has this website's own address written into it, so every
		// website on this port needs its own copy.
		return tenantPublicHost(r, loadConfig()) + r.URL.RequestURI()
	}
	return ""
}

var staticJSRef = regexp.MustCompile(`(/static/js/[A-Za-z0-9_.~-]+\.js)(["'])`)

// freshStaticJS puts the website's name in the address of the page's scripts. Browsers
// and the web server in front of this app save scripts by address, so a shared address
// hands one website's copy to all the others.
func freshStaticJS(body []byte, host string) []byte {
	return staticJSRef.ReplaceAll(body, []byte("${1}?site="+url.QueryEscape(host)+"${2}"))
}

// freshChunkJS does the same for the scripts that the page loads later on.
func freshChunkJS(body []byte, host string) []byte {
	return bytes.ReplaceAll(body, []byte(`+".chunk.js"}`), []byte(`+".chunk.js?site=`+url.QueryEscape(host)+`"}`))
}

func cdnFilePath(key string) (bodyPath, metaPath string) {
	sum := sha256.Sum256([]byte(key))
	name := hex.EncodeToString(sum[:])
	return filepath.Join(cdnCacheDir, name), filepath.Join(cdnCacheDir, name+".meta")
}

func joinCDNFlight(key string) (leader bool, done <-chan struct{}) {
	flight := &cdnFlight{done: make(chan struct{})}
	actual, loaded := cdnFlights.LoadOrStore(key, flight)
	if loaded {
		return false, actual.(*cdnFlight).done
	}
	return true, flight.done
}

func completeCDNFlight(key string) {
	if key == "" {
		return
	}
	if value, ok := cdnFlights.LoadAndDelete(key); ok {
		close(value.(*cdnFlight).done)
	}
}

func serveCachedCDN(w http.ResponseWriter, r *http.Request) bool {
	key := cdnCacheKey(r)
	if key == "" {
		return false
	}
	if serveDiskCDN(w, key) {
		return true
	}
	leader, done := joinCDNFlight(key)
	if leader {
		return false
	}
	<-done
	return serveDiskCDN(w, key)
}

func serveDiskCDN(w http.ResponseWriter, key string) bool {
	bodyPath, metaPath := cdnFilePath(key)
	metaBytes, err := os.ReadFile(metaPath)
	if err != nil {
		return false
	}
	var meta cdnMeta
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
	w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
	w.Header().Del("Pragma")
	w.Header().Del("Expires")
	w.Header().Set("X-Proxy-Cache", "HIT")
	w.Header().Set("X-Jungle-Cache", "disk")
	if meta.Status == 0 {
		meta.Status = http.StatusOK
	}
	w.WriteHeader(meta.Status)
	n, _ := io.Copy(w, file)
	log.Printf("[CDN_CACHE] HIT %s (%d bytes)", key, n)
	return true
}

func storeCDNCache(r *http.Request, status int, contentType string, body []byte) {
	key := cdnCacheKey(r)
	if key == "" || status != http.StatusOK || len(body) == 0 || len(body) > cdnCacheMax {
		return
	}
	ct := strings.ToLower(contentType)
	if strings.Contains(ct, "text/html") || strings.Contains(ct, "json") ||
		strings.Contains(ct, "text/event-stream") {
		return
	}
	if err := os.MkdirAll(cdnCacheDir, 0o755); err != nil {
		return
	}
	bodyPath, metaPath := cdnFilePath(key)
	tmp := bodyPath + ".tmp"
	if err := os.WriteFile(tmp, body, 0o644); err != nil {
		return
	}
	if err := os.Rename(tmp, bodyPath); err != nil {
		_ = os.Remove(tmp)
		return
	}
	meta, _ := json.Marshal(cdnMeta{ContentType: contentType, Status: status})
	_ = os.WriteFile(metaPath, meta, 0o644)
	log.Printf("[CDN_CACHE] STORE %s (%d bytes)", key, len(body))
}

func sweepCDNCache() {
	entries, err := os.ReadDir(cdnCacheDir)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-cdnCacheTTL)
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || info.ModTime().After(cutoff) {
			continue
		}
		_ = os.Remove(filepath.Join(cdnCacheDir, entry.Name()))
	}
}

func startCDNCacheSweep() {
	go func() {
		for {
			time.Sleep(30 * time.Minute)
			sweepCDNCache()
		}
	}()
}
