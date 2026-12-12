package main

import (
	"crypto/tls"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// Semrush micro-frontends (Domain Overview widgets, etc.) load mf-manifest.json
// from static.semrush.com / cdn.semrush.com. Seoshope's upstream leaves those as
// absolute cross-origin URLs, so the browser hits CORS and the page stays on
// skeleton loaders. Proxy them same-origin under /static-proxy etc.

func resolveSemrushCDN(path string) (host, upPath string, ok bool) {
	switch {
	case strings.HasPrefix(path, "/static-proxy/") || path == "/static-proxy":
		return "static.semrush.com", "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/static-proxy"), "/"), true
	case strings.HasPrefix(path, "/cdn-proxy/") || path == "/cdn-proxy":
		return "cdn.semrush.com", "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/cdn-proxy"), "/"), true
	case strings.HasPrefix(path, "/secure-proxy/") || path == "/secure-proxy":
		return "secure.semrush.com", "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/secure-proxy"), "/"), true
	case strings.HasPrefix(path, "/ai-proxy/") || path == "/ai-proxy":
		return "ai-visibility-index.semrush.com", "/" + strings.TrimPrefix(strings.TrimPrefix(path, "/ai-proxy"), "/"), true
	default:
		return "", "", false
	}
}

func setCDNCorsHeaders(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		origin = "*"
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, Origin, Referer, Range")
	w.Header().Set("Access-Control-Max-Age", "86400")
}

func serveSemrushCDN(w http.ResponseWriter, r *http.Request, publicOrigin, publicHost string) bool {
	host, upPath, ok := resolveSemrushCDN(r.URL.Path)
	if !ok {
		return false
	}
	setCDNCorsHeaders(w, r)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return true
	}

	target := "https://" + host + upPath
	if r.URL.RawQuery != "" {
		target += "?" + r.URL.RawQuery
	}
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, target, nil)
	if err != nil {
		http.Error(w, "bad cdn request", http.StatusBadGateway)
		return true
	}
	upReq.Host = host
	upReq.Header.Set("Host", host)
	upReq.Header.Set("User-Agent", r.UserAgent())
	if upReq.Header.Get("User-Agent") == "" {
		upReq.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	}
	upReq.Header.Set("Accept", r.Header.Get("Accept"))
	if upReq.Header.Get("Accept") == "" {
		upReq.Header.Set("Accept", "*/*")
	}
	upReq.Header.Set("Accept-Language", r.Header.Get("Accept-Language"))
	upReq.Header.Set("Referer", "https://www.semrush.com/")
	upReq.Header.Set("Origin", "https://www.semrush.com")

	client := &http.Client{
		Timeout: 45 * time.Second,
		Transport: &http.Transport{
			Proxy:               http.ProxyFromEnvironment,
			TLSClientConfig:     &tls.Config{MinVersion: tls.VersionTLS12},
			MaxIdleConns:        64,
			IdleConnTimeout:     90 * time.Second,
			TLSHandshakeTimeout: 15 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	resp, err := client.Do(upReq)
	if err != nil {
		log.Printf("[RCP_CDN] %s %s fetch error: %v", host, upPath, err)
		http.Error(w, "cdn upstream error", http.StatusBadGateway)
		return true
	}
	defer resp.Body.Close()

	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	for k, vals := range resp.Header {
		lk := strings.ToLower(k)
		if lk == "set-cookie" || lk == "content-length" || lk == "content-security-policy" ||
			lk == "strict-transport-security" || lk == "x-frame-options" ||
			strings.HasPrefix(lk, "access-control-") {
			continue
		}
		for _, v := range vals {
			w.Header().Add(k, v)
		}
	}
	setCDNCorsHeaders(w, r)
	if strings.Contains(ct, "javascript") || strings.Contains(ct, "json") || strings.Contains(ct, "text/css") || strings.Contains(ct, "text/plain") {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		out := rewriteUpstreamText(string(raw), "https://"+host, host, publicOrigin, publicHost)
		w.Header().Del("Content-Encoding")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.WriteString(w, out)
		return true
	}
	w.WriteHeader(resp.StatusCode)
	if r.Method != http.MethodHead {
		_, _ = io.Copy(w, io.LimitReader(resp.Body, 20<<20))
	}
	return true
}
