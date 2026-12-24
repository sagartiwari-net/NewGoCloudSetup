package main

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"
)

// Videos, pictures and libraries on these hosts are fetched without the account's cookie, so they do not
// need the account's proxy either. A proxy is made for small pages and slows a video down badly.
func isPublicCDNHost(host string) bool {
	host = strings.ToLower(strings.TrimSuffix(host, ":443"))
	for _, suffix := range []string{".cloudfront.net", ".amazonaws.com", ".gstatic.com", ".jsdelivr.net", ".sentry-cdn.com"} {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return host == "s3.amazonaws.com" || host == "fonts.googleapis.com" || host == "cdnjs.cloudflare.com"
}

// fetchUpstream sends the request through the account's proxy, and files of a public CDN directly.
// If the CDN refuses this server, the proxy is used after all.
func fetchUpstream(st accountState, req *http.Request, cookieStr, proxy string) (*http.Response, error) {
	read := req.Method == http.MethodGet || req.Method == http.MethodHead
	if read && strings.TrimSpace(proxy) != "" && isPublicCDNHost(req.URL.Host) && req.Header.Get("Cookie") == "" {
		resp, err := doUpstreamWith429Retry(st, req.WithContext(context.WithValue(req.Context(), proxyContextKey, "")), cookieStr)
		if err == nil && resp.StatusCode != http.StatusForbidden && resp.StatusCode != http.StatusTooManyRequests {
			return resp, nil
		}
		if req.Context().Err() != nil {
			return resp, err
		}
		if resp != nil {
			resp.Body.Close()
		}
		log.Printf("[CDN] direct fetch refused by %s, using the account proxy", req.URL.Host)
	}
	return doUpstreamWith429Retry(st, req, cookieStr)
}

// noteSlowUpstream names the requests that make a page wait. The query is left out: it can hold signatures.
func noteSlowUpstream(r *http.Request, status int, started time.Time, proxied bool) {
	if waited := time.Since(started); waited > 2*time.Second {
		log.Printf("[SLOW] waited=%.1fs status=%d proxy=%v %s %s", waited.Seconds(), status, proxied, r.Method, r.URL.Path)
	}
}

// isTagManagerRequest matches Google Tag Manager on Coursera's own domain. It loads about 800 KB of tracking
// scripts on every page, and nothing on the page depends on them.
func isTagManagerRequest(r *http.Request) bool {
	return r.Method == http.MethodGet && strings.HasPrefix(r.URL.Query().Get("id"), "GTM-")
}

func isMediaType(contentType string) bool {
	ct := strings.ToLower(contentType)
	return strings.HasPrefix(ct, "video/") || strings.HasPrefix(ct, "audio/")
}
