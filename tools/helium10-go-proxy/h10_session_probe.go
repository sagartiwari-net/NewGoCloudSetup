package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Helium serves its app page with status 200 even to a signed-out account, and
// answers the login check with 200 {"logged":false}. Nothing in the HTML shows
// that the cookie died, so without this check the page loads forever.

const (
	h10ProbeTimeout  = 8 * time.Second
	h10ProbeAliveTTL = time.Minute
)

// h10ProbeAlive remembers accounts that were signed in a moment ago. Dead results
// are not remembered, so a freshly pasted cookie works on the next page load.
var h10ProbeAlive sync.Map // account ID + cookie hash -> time.Time

func h10IsPageLoad(r *http.Request, path string) bool {
	if r.Method != http.MethodGet || isPublicAssetPath(path) || strings.HasPrefix(path, "/api/") {
		return false
	}
	if dest := r.Header.Get("Sec-Fetch-Dest"); dest != "" {
		return dest == "document"
	}
	return strings.Contains(r.Header.Get("Accept"), "text/html")
}

// h10SaysLoggedOut is true only for a clear {"logged":false}. A timeout, a block
// page or an unknown answer must never sign out a working account.
func h10SaysLoggedOut(status int, body []byte) bool {
	var answer struct {
		Logged *bool `json:"logged"`
	}
	return status == http.StatusOK && json.Unmarshal(body, &answer) == nil &&
		answer.Logged != nil && !*answer.Logged
}

func h10AccountLoggedOut(ctx context.Context, cfg Config, acc ToolAccount) bool {
	cookie := parseCookieFromDB(acc.Cookie)
	key := fmt.Sprintf("%d:%x", acc.ID, sha256.Sum256([]byte(cookie)))
	if at, ok := h10ProbeAlive.Load(key); ok {
		if time.Since(at.(time.Time)) < h10ProbeAliveTTL {
			return false
		}
		h10ProbeAlive.Delete(key)
	}
	ctx, cancel := context.WithTimeout(ctx, h10ProbeTimeout)
	defer cancel()
	// Ask twice before giving up on an account.
	for try := 0; try < 2; try++ {
		status, body, err := h10CheckLogin(ctx, cfg, acc, cookie)
		if err != nil {
			log.Printf("[H10] login probe skipped account=%s(ID:%d): %v", acc.Name, acc.ID, err)
			return false
		}
		if !h10SaysLoggedOut(status, body) {
			if status == http.StatusOK {
				h10ProbeAlive.Store(key, time.Now())
			}
			return false
		}
	}
	log.Printf("[H10] cookie is signed out account=%s(ID:%d)", acc.Name, acc.ID)
	return true
}

func h10CheckLogin(ctx context.Context, cfg Config, acc ToolAccount, cookie string) (int, []byte, error) {
	target := strings.TrimSuffix(cfg.TargetURL, "/")
	req, err := http.NewRequestWithContext(context.WithValue(ctx, proxyContextKey, acc.Proxy),
		http.MethodGet, target+"/extension/check-login", nil)
	if err != nil {
		return 0, nil, err
	}
	ua := acc.UserAgent
	if ua == "" {
		ua = cfg.UserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Referer", target+"/")
	req.Header.Set("Cookie", cookie)
	resp, err := httpClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	body, err := decompressBody(resp)
	return resp.StatusCode, body, err
}

// logHeliumCookieRenewal notes when Helium hands out a new login cookie. The proxy
// does not save those, so this shows whether that is why saved cookies die.
func logHeliumCookieRenewal(resp *http.Response, acc ToolAccount) {
	var names []string
	for _, c := range resp.Cookies() {
		if c.Name == "sid" || c.Name == "_identity" || c.Name == "dsik" {
			names = append(names, c.Name)
		}
	}
	if len(names) > 0 {
		log.Printf("[H10] new login cookie from Helium names=%s account=%s(ID:%d) path=%s",
			strings.Join(names, ","), acc.Name, acc.ID, resp.Request.URL.Path)
	}
}
