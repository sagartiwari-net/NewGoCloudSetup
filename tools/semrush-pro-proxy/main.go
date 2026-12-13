package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

const (
	upstreamBase = "https://www.semrush.com"
	defaultUA    = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
)

type poolAccount struct {
	ID        int    `json:"id"`
	WebsiteID int    `json:"website_id"`
	ToolName  string `json:"tool_name"`
	Email     string `json:"email"`
	Cookie    string `json:"cookie"`
	Proxy     string `json:"proxy"`
	Status    string `json:"status"`
}

type poolResp struct {
	OK       bool        `json:"ok"`
	Account  poolAccount `json:"account"`
	Error    string      `json:"error"`
	Attempts []string    `json:"attempts"`
}

type poolCache struct {
	mu         sync.RWMutex
	failoverMu sync.Mutex
	byKey      map[string]poolAccount
	panelURL   string
	defWid     string
	client     *http.Client
}

func newPoolCache(panelURL, defWid string) *poolCache {
	return &poolCache{
		byKey:    map[string]poolAccount{},
		panelURL: strings.TrimRight(panelURL, "/"),
		defWid:   strings.TrimSpace(defWid),
		client:   &http.Client{Timeout: 30 * time.Second},
	}
}

func (pc *poolCache) cacheKey(host string) string {
	h := strings.ToLower(strings.TrimSpace(host))
	if i := strings.Index(h, ":"); i >= 0 {
		h = h[:i]
	}
	if pc.defWid != "" && (h == "localhost" || h == "127.0.0.1" || h == "") {
		return "wid:" + pc.defWid
	}
	return "host:" + h
}

func (pc *poolCache) getActive(host string) (poolAccount, error) {
	key := pc.cacheKey(host)
	pc.mu.RLock()
	if acc, ok := pc.byKey[key]; ok && acc.Cookie != "" {
		pc.mu.RUnlock()
		return acc, nil
	}
	pc.mu.RUnlock()

	q := url.Values{}
	if strings.HasPrefix(key, "wid:") {
		q.Set("website_id", strings.TrimPrefix(key, "wid:"))
	} else {
		q.Set("host", strings.TrimPrefix(key, "host:"))
	}
	resp, err := pc.client.Get(pc.panelURL + "/api/internal/pool/active?" + q.Encode())
	if err != nil {
		return poolAccount{}, err
	}
	defer resp.Body.Close()
	var pr poolResp
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		return poolAccount{}, err
	}
	if !pr.OK || pr.Account.Cookie == "" {
		return poolAccount{}, fmt.Errorf("pool active failed: %s", pr.Error)
	}
	pc.mu.Lock()
	pc.byKey[key] = pr.Account
	pc.mu.Unlock()
	log.Printf("[POOL] loaded active account key=%s id=%d email=%s", key, pr.Account.ID, pr.Account.Email)
	return pr.Account, nil
}

func (pc *poolCache) failover(host string, failedID int, reason string) (poolAccount, error) {
	key := pc.cacheKey(host)
	pc.failoverMu.Lock()
	defer pc.failoverMu.Unlock()

	// Double-check: if another concurrent request already switched away from failedID, reuse immediately!
	pc.mu.RLock()
	if cur, ok := pc.byKey[key]; ok && cur.Cookie != "" && cur.ID != failedID {
		pc.mu.RUnlock()
		return cur, nil
	}
	pc.mu.RUnlock()

	payload := map[string]any{
		"failed_account_id": failedID,
		"mark_status":       "disabled",
		"reason":            reason,
	}
	if strings.HasPrefix(key, "wid:") {
		var wid int
		fmt.Sscanf(strings.TrimPrefix(key, "wid:"), "%d", &wid)
		payload["website_id"] = wid
	} else {
		payload["host"] = strings.TrimPrefix(key, "host:")
	}
	body, _ := json.Marshal(payload)
	resp, err := pc.client.Post(pc.panelURL+"/api/internal/pool/failover", "application/json", bytes.NewReader(body))
	if err != nil {
		return poolAccount{}, err
	}
	defer resp.Body.Close()
	var pr poolResp
	if err := json.NewDecoder(resp.Body).Decode(&pr); err != nil {
		return poolAccount{}, err
	}
	if !pr.OK || pr.Account.Cookie == "" {
		return poolAccount{}, fmt.Errorf("pool failover failed: %s (attempts=%v)", pr.Error, pr.Attempts)
	}
	pc.mu.Lock()
	pc.byKey[key] = pr.Account
	pc.mu.Unlock()
	log.Printf("[POOL] FAILOVER key=%s failed_id=%d -> new_id=%d email=%s reason=%q attempts=%v",
		key, failedID, pr.Account.ID, pr.Account.Email, reason, pr.Attempts)
	return pr.Account, nil
}

func normalizeProxyAddr(raw string) string {
	p := strings.TrimSpace(raw)
	if p == "" {
		return ""
	}
	if strings.Contains(p, "://") {
		return p
	}
	parts := strings.Split(p, ":")
	if len(parts) == 4 {
		return fmt.Sprintf("http://%s:%s@%s:%s", url.QueryEscape(parts[2]), url.QueryEscape(parts[3]), parts[0], parts[1])
	}
	return "http://" + p
}

func transportForProxy(proxyRaw string) *http.Transport {
	tr := &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   15 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
	}
	if p := normalizeProxyAddr(proxyRaw); p != "" {
		if pu, err := url.Parse(p); err == nil {
			tr.Proxy = http.ProxyURL(pu)
		}
	}
	return tr
}

func isBlockedSemrushPath(p string) bool {
	low := strings.ToLower(strings.TrimSpace(p))
	for _, prefix := range []string{
		"/logout", "/sso/logout", "/billing", "/accounts/profile",
		"/accounts/subscription", "/accounts/security", "/accounts/users",
		"/accounts/api", "/corporate",
	} {
		if strings.HasPrefix(low, prefix) {
			return true
		}
	}
	return false
}

func isAuthFailure(status int, loc string) (bool, string) {
	if status >= 300 && status < 400 {
		low := strings.ToLower(loc)
		if strings.Contains(low, "/login") || strings.Contains(low, "/sso/") {
			return true, "redirect_to_login:" + loc
		}
	}
	if status == http.StatusUnauthorized {
		return true, "http_401"
	}
	return false, ""
}

func doUpstream(r *http.Request, bodyBytes []byte, acc poolAccount) (*http.Response, error) {
	targetURL := upstreamBase + r.URL.RequestURI()
	var bodyReader io.Reader
	if len(bodyBytes) > 0 {
		bodyReader = bytes.NewReader(bodyBytes)
	}
	upReq, err := http.NewRequestWithContext(r.Context(), r.Method, targetURL, bodyReader)
	if err != nil {
		return nil, err
	}
	for k, vals := range r.Header {
		lk := strings.ToLower(k)
		if lk == "host" || lk == "cookie" || lk == "accept-encoding" || lk == "connection" || lk == "content-length" ||
			lk == "x-real-ip" || lk == "forwarded" || lk == "via" || lk == "true-client-ip" ||
			strings.HasPrefix(lk, "x-forwarded-") || strings.HasPrefix(lk, "cf-") || strings.HasPrefix(lk, "x-device-") {
			continue
		}
		for _, v := range vals {
			if lk == "referer" {
				v = strings.ReplaceAll(v, "https://"+r.Host, upstreamBase)
				v = strings.ReplaceAll(v, "http://"+r.Host, upstreamBase)
			}
			upReq.Header.Add(k, v)
		}
	}
	upReq.Header.Set("Host", "www.semrush.com")
	upReq.Header.Set("Origin", "https://www.semrush.com")
	upReq.Header.Set("Referer", "https://www.semrush.com/")
	upReq.Header.Set("User-Agent", defaultUA)
	upReq.Header.Set("Cookie", acc.Cookie)

	client := &http.Client{
		Transport: transportForProxy(acc.Proxy),
		Timeout:   30 * time.Second,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return client.Do(upReq)
}

func main() {
	addr := strings.TrimSpace(os.Getenv("SEMRUSH_PRO_ADDR"))
	if addr == "" {
		addr = "127.0.0.1:8095"
	}
	panelURL := strings.TrimSpace(os.Getenv("PANEL_API_URL"))
	if panelURL == "" {
		panelURL = "http://127.0.0.1:18090"
	}
	defWid := strings.TrimSpace(os.Getenv("SEMRUSH_PRO_WEBSITE_ID"))
	requireAccess := strings.TrimSpace(os.Getenv("SEMRUSH_PRO_REQUIRE_ACCESS")) == "1"
	pc := newPoolCache(panelURL, defWid)
	gate := newAccessGate(panelURL, requireAccess)

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/access" {
			gate.handleAccess(w, r)
			return
		}
		if r.URL.Path == "/__pro_device_bind" {
			gate.handleDeviceBind(w, r)
			return
		}
		if r.URL.Path == "/__pro_limits" {
			du, dl, mu, ml, showLim, ok := gate.getUsageSnapshot(r)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if !ok {
				w.WriteHeader(http.StatusUnauthorized)
				_ = json.NewEncoder(w).Encode(map[string]any{"session_invalid": true, "show_limit": false})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"show_limit": showLim, "day_used": du, "day_limit": dl, "min_used": mu, "min_limit": ml,
			})
			return
		}
		if r.URL.Path == "/__pro_health" {
			acc, err := pc.getActive(r.Host)
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Cache-Control", "no-store")
			if err != nil {
				log.Printf("[PROXY] __pro_health host=%s: %v", r.Host, err)
				w.WriteHeader(503)
				_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error": "no_active_account"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "account_id": acc.ID})
			return
		}
		if !gate.requireSession(w, r) {
			return
		}
		if isBlockedSemrushPath(r.URL.Path) {
			writeGatePage(w, http.StatusForbidden, "Action Not Allowed", "This account settings or logout page is restricted on shared accounts.")
			return
		}

		var bodyBytes []byte
		if r.Body != nil {
			bodyBytes, _ = io.ReadAll(io.LimitReader(r.Body, 10<<20))
			r.Body.Close()
		}

		acc, err := pc.getActive(r.Host)
		if err != nil {
			log.Printf("[PROXY] pool unavailable host=%s: %v", r.Host, err)
			writeGatePage(w, http.StatusServiceUnavailable, "Service Unavailable", "No active Semrush account is configured for this site right now. Please try again after the operator updates the cookie.")
			return
		}

		resp, err := doUpstream(r, bodyBytes, acc)
		if err != nil {
			writeGatePage(w, http.StatusBadGateway, "Upstream Error", "Could not reach Semrush right now. Please try again.")
			return
		}

		if failed, reason := isAuthFailure(resp.StatusCode, resp.Header.Get("Location")); failed {
			resp.Body.Close()
			log.Printf("[PROXY] detected auth failure on account id=%d email=%s reason=%s -> triggering failover", acc.ID, acc.Email, reason)
			newAcc, ferr := pc.failover(r.Host, acc.ID, reason)
			if ferr != nil {
				writeGatePage(w, http.StatusServiceUnavailable, "Account Pool Exhausted", "All standby accounts failed. Please add fresh accounts in Auto-Pool Tools.")
				return
			}
			resp, err = doUpstream(r, bodyBytes, newAcc)
			if err != nil {
				writeGatePage(w, http.StatusBadGateway, "Upstream Error", "Retry failed. Please refresh the page.")
				return
			}
			acc = newAcc
		}
		defer resp.Body.Close()

		scheme := "http"
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			scheme = "https"
		}
		publicOrigin := scheme + "://" + r.Host

		for k, vals := range resp.Header {
			lk := strings.ToLower(k)
			if lk == "set-cookie" || lk == "content-length" || lk == "content-security-policy" || lk == "strict-transport-security" || lk == "x-frame-options" {
				continue
			}
			for _, v := range vals {
				if lk == "location" {
					v = strings.ReplaceAll(v, "https://www.semrush.com", publicOrigin)
				}
				w.Header().Add(k, v)
			}
		}
		w.Header().Set("X-Semrush-Pro-Account", acc.Email)
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		if strings.Contains(ct, "text/html") {
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
			rawHTML, _ := io.ReadAll(resp.Body)
			injected := injectProOverlay(string(rawHTML))
			w.WriteHeader(resp.StatusCode)
			_, _ = io.WriteString(w, injected)
			return
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	})

	log.Printf("semrush-pro-proxy listening on http://%s (panel=%s default_website_id=%s)", addr, panelURL, defWid)
	log.Fatal(http.ListenAndServe(addr, handler))
}
