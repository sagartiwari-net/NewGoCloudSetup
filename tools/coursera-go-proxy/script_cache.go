package main

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"
)

// Raise this when scrubCourseraEnvJS changes, so scripts stored by an older build are not used.
const scriptScrubVersion = "1"

// Browsers keep a script for a day only: a stored copy cannot be corrected from here.
const scriptBrowserCache = "public, max-age=86400"

// A hash or a version number in the address means a new release gets a new address.
var versionedScriptRe = regexp.MustCompile(`(?i)[./_-][0-9a-f]{12,}[./_-]|/\d+\.\d+\.\d+/`)

func isScriptPath(p string) bool {
	p, _, _ = strings.Cut(p, "?")
	return strings.HasSuffix(strings.ToLower(p), ".js")
}

func isVersionedScript(p string) bool {
	p, _, _ = strings.Cut(p, "?")
	return isScriptPath(p) && versionedScriptRe.MatchString(p)
}

// staticRequestKey names a stored file. The query belongs to it (images are resized by it), stylesheets hold
// the visitor's own domain, and scripts depend on how this build edits them.
func staticRequestKey(r *http.Request, publicHost string, cfg Config) string {
	key := r.URL.Path
	if r.URL.RawQuery != "" {
		key += "?" + r.URL.RawQuery
	}
	extra := ""
	switch strings.ToLower(path.Ext(r.URL.Path)) {
	case ".js":
		sum := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%+v", scriptScrubVersion, cfg.Replacements)))
		extra = fmt.Sprintf("js=%x", sum[:6])
	case ".woff2", ".woff", ".ttf", ".eot", ".png", ".jpg", ".jpeg", ".gif", ".svg", ".ico", ".webp", ".map":
	default:
		extra = "host=" + publicHost
	}
	if extra == "" {
		return key
	}
	if r.URL.RawQuery == "" {
		key += "?"
	}
	return key + "#" + extra
}

func gzipBytes(body []byte) []byte {
	var out bytes.Buffer
	zw := gzip.NewWriter(&out)
	_, _ = zw.Write(body)
	_ = zw.Close()
	return out.Bytes()
}

func gunzipBytes(body []byte) ([]byte, error) {
	zr, err := gzip.NewReader(bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(zr)
}

// writeScript stores an edited script when its address is versioned, and sends it compressed.
func writeScript(w http.ResponseWriter, r *http.Request, key, contentType string, body []byte) {
	h := w.Header()
	// These describe the original file. Kept, they would let the browser hold on to an old edit.
	h.Del("ETag")
	h.Del("Last-Modified")
	h.Del("Pragma")
	h.Del("Expires")
	if !isVersionedScript(r.URL.Path) {
		h.Set("Cache-Control", "no-store, no-cache, must-revalidate")
		h.Set("Pragma", "no-cache")
		h.Set("Expires", "0")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
		return
	}
	ent := &staticCacheEntry{status: http.StatusOK, contentType: contentType, encoding: "gzip", body: gzipBytes(body)}
	putStaticCached(r.Method, key, ent.status, contentType, ent.encoding, ent.body)
	serveStaticCached(w, r, ent)
}

func sweepStaticMemory() {
	now := time.Now()
	staticAssetCache.Range(func(k, v any) bool {
		if now.After(v.(*staticCacheEntry).expires) {
			staticAssetCache.Delete(k)
		}
		return true
	})
}
