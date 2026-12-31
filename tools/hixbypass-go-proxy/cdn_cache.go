package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	cdnCacheDir = "cdn-cache"
	cdnCacheTTL = 72 * time.Hour
	cdnCacheMax = 20 << 20
	// Raise this when rewriteCDNFile changes, so files stored by an older build are not used.
	cdnCacheVersion = "1"
)

// The page finds its address rules by the site's own host name. On our host they would match nothing.
var hostRule = []byte(`(dev.|test123.|)hixbypass.com(|.localhost)`)

func rewriteCDNFile(body []byte, contentType string, c Config, base string) []byte {
	if !strings.Contains(contentType, "javascript") && !strings.Contains(contentType, "css") {
		return body
	}
	return rewriteHosts(bytes.ReplaceAll(body, hostRule, []byte(`.*`)), c, base)
}

func serveCDN(w http.ResponseWriter, r *http.Request, c Config, base string) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	target := c.CDNURL + "/" + strings.TrimPrefix(r.URL.RequestURI(), hixCDNPrefix)
	sum := sha256.Sum256([]byte(cdnCacheVersion + " " + base + " " + target))
	file := filepath.Join(cdnCacheDir, hex.EncodeToString(sum[:]))
	if info, err := os.Stat(file); err == nil && time.Since(info.ModTime()) < cdnCacheTTL {
		if b, err := os.ReadFile(file); err == nil {
			if ct, body, ok := bytes.Cut(b, []byte("\n")); ok {
				writeCDN(w, r, string(ct), body)
				return
			}
		}
	}
	resp, err := fetchUpstream(r, c, target, nil, "", "")
	if err != nil {
		log.Printf("[CDN] %s: %v", r.URL.Path, err)
		http.Error(w, "upstream error", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	body, err := readBody(resp)
	if err != nil {
		http.Error(w, "read error", http.StatusBadGateway)
		return
	}
	ct := resp.Header.Get("Content-Type")
	if resp.StatusCode != http.StatusOK || strings.Contains(ct, "text/html") {
		copyHeaders(w, resp.Header, c, base)
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(body)
		return
	}
	body = rewriteCDNFile(body, ct, c, base)
	if r.Method == http.MethodGet && r.Header.Get("Range") == "" && len(body) > 0 && len(body) <= cdnCacheMax {
		storeCDN(file, ct, body)
	}
	writeCDN(w, r, ct, body)
}

func writeCDN(w http.ResponseWriter, r *http.Request, ct string, body []byte) {
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "public, max-age=86400")
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

func storeCDN(file, ct string, body []byte) {
	if os.MkdirAll(cdnCacheDir, 0o755) != nil {
		return
	}
	tmp, err := os.CreateTemp(cdnCacheDir, "new-*")
	if err != nil {
		return
	}
	_, err = tmp.Write(append([]byte(ct+"\n"), body...))
	if cerr := tmp.Close(); err != nil || cerr != nil || os.Rename(tmp.Name(), file) != nil {
		_ = os.Remove(tmp.Name())
	}
}

func startCDNCacheSweep() {
	go func() {
		for {
			if entries, err := os.ReadDir(cdnCacheDir); err == nil {
				for _, e := range entries {
					if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > cdnCacheTTL {
						_ = os.Remove(filepath.Join(cdnCacheDir, e.Name()))
					}
				}
			}
			time.Sleep(30 * time.Minute)
		}
	}()
}
