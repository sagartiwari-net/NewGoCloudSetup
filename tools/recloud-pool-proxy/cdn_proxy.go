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
// from static.semrush.com / cdn.semrush.com. Seoshope's accesstool gateway already
// exposes those as same-site /__sproxy__/… (cookie-authenticated). Anonymous hits
// to static.semrush.com get GCS AccessDenied — so for accesstool we must keep
// traffic on /__sproxy__ through the slot cookie, and never leak upstream
// Access-Control-Allow-Origin: https://semnew.accesstool.in to the browser.

func cdnPrefixForUpstream(upHost string) string {
	h := strings.ToLower(strings.TrimSpace(upHost))
	if strings.Contains(h, "accesstool.in") || strings.Contains(h, "seoshope") {
		return "/__sproxy__"
	}
	return "/static-proxy"
}

func isAccesstoolSproxyPath(path string) bool {
	return strings.HasPrefix(path, "/__sproxy__/") || path == "/__sproxy__" ||
		strings.HasPrefix(path, "/__cproxy__/") || path == "/__cproxy__"
}

// remapCDNPathForSlot rewrites our generic /static-proxy|/cdn-proxy paths onto
// accesstool's cookie-authenticated /__sproxy__|/__cproxy__ gateways.
func remapCDNPathForSlot(path, upHost string) string {
	if cdnPrefixForUpstream(upHost) != "/__sproxy__" {
		return path
	}
	switch {
	case strings.HasPrefix(path, "/static-proxy/"):
		return "/__sproxy__/" + strings.TrimPrefix(path, "/static-proxy/")
	case path == "/static-proxy":
		return "/__sproxy__"
	case strings.HasPrefix(path, "/cdn-proxy/"):
		return "/__cproxy__/" + strings.TrimPrefix(path, "/cdn-proxy/")
	case path == "/cdn-proxy":
		return "/__cproxy__"
	default:
		return path
	}
}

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

func setProxyCorsHeaders(w http.ResponseWriter, r *http.Request) {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		if h := strings.TrimSpace(r.Host); h != "" {
			origin = scheme + "://" + h
		} else {
			origin = "*"
		}
	}
	w.Header().Del("Access-Control-Allow-Origin")
	w.Header().Set("Access-Control-Allow-Origin", origin)
	w.Header().Set("Access-Control-Allow-Credentials", "true")
	w.Header().Set("Vary", "Origin")
	w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PUT, PATCH, DELETE, OPTIONS")
	w.Header().Set("Access-Control-Allow-Headers", "Accept, Accept-Language, Authorization, Cache-Control, Content-Type, Pragma, X-Report, X-Request-Id, X-Requested-With, Connect-Protocol-Version, Connect-Content-Encoding, Connect-Accept-Encoding, X-Grpc-Web, X-User-Agent, Sentry-Trace, Baggage, Range, Origin, Referer")
	w.Header().Set("Access-Control-Expose-Headers", "Cache-Control, Content-Length, Date, Expires, Server, Transfer-Encoding, X-Recloud-Pool-Slot")
	w.Header().Set("Access-Control-Max-Age", "86400")
}

// setCDNCorsHeaders keeps the older name used by serveSemrushCDN.
func setCDNCorsHeaders(w http.ResponseWriter, r *http.Request) {
	setProxyCorsHeaders(w, r)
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
