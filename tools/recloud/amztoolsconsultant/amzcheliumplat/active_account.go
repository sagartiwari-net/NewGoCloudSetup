package main

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

// The provider opens whatever account id is in the link and names none when there
// is no id. The app then picks one from a long list, and most of those are refused
// a token, which sends it to sign-in and back forever. The token call without an id
// answers with the account this login really uses, so ask that first and put it in
// the link.

const (
	helium10TokenPath = "/api/v1/site/token"
	activeAccountLife = 2 * time.Minute
)

type activeAccount struct {
	id   string
	till time.Time
}

var activeAccounts sync.Map

// workingAccountURL returns the link to open instead of this one, or "" to carry on.
func workingAccountURL(r *http.Request, acc ToolAccount, base *url.URL) string {
	if acc.ID == 0 || r.Method != http.MethodGet || !isDocumentNavigation(r) || r.Header.Get("Sec-Fetch-Dest") == "iframe" || !isAppPage(r.URL.Path) {
		return ""
	}
	query := r.URL.Query()
	asked := query.Get("accountId")
	key := derivedKey(acc, r)
	id := ""
	if v, ok := activeAccounts.Load(key); ok && time.Now().Before(v.(activeAccount).till) {
		id = v.(activeAccount).id
	} else {
		var status int
		id, status = askAccount(r, acc, base, "")
		if id == "" {
			log.Printf("[ACCOUNT] working account not found, status=%d", status)
			return ""
		}
		now := time.Now()
		activeAccounts.Range(func(k, v any) bool {
			if now.After(v.(activeAccount).till) {
				activeAccounts.Delete(k)
			}
			return true
		})
		activeAccounts.Store(key, activeAccount{id: id, till: now.Add(activeAccountLife)})
	}
	if asked == id {
		return ""
	}
	if asked != "" {
		// Another account is fine when the provider accepts it.
		if _, status := askAccount(r, acc, base, asked); status != http.StatusForbidden && status != http.StatusUnauthorized {
			return ""
		}
	}
	log.Printf("[ACCOUNT] %s account %q -> %s", r.URL.Path, asked, id)
	query.Set("accountId", id)
	return r.URL.Path + "?" + query.Encode()
}

func isAppPage(p string) bool {
	if p == "" || p == "/" || isLoginPath(p) || path.Ext(p) != "" {
		return false
	}
	for _, prefix := range []string{"/api/", "/user/", "/site/", "/__", "/cdn-cgi/", "/no-access/"} {
		if strings.HasPrefix(p, prefix) {
			return false
		}
	}
	return true
}

// askAccount asks for a token and returns only the account it is for.
func askAccount(r *http.Request, acc ToolAccount, base *url.URL, id string) (string, int) {
	uri := helium10TokenPath
	if id != "" {
		uri += "?accountId=" + url.QueryEscape(id)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, upstreamURL(base, uri), nil)
	if err != nil {
		return "", 0
	}
	setBareUpstreamHeaders(req, r)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Accept-Encoding", "gzip, deflate, br")
	req.Header.Set("Cookie", cookiesForUpstream(acc, r))
	resp, err := upstreamClient.Do(req)
	if err != nil {
		return "", 0
	}
	defer resp.Body.Close()
	body, err := readUpstreamBody(resp)
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", resp.StatusCode
	}
	var out struct {
		Data struct {
			Account struct {
				ID int64 `json:"id"`
			} `json:"account"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &out) != nil || out.Data.Account.ID <= 0 {
		return "", resp.StatusCode
	}
	return strconv.FormatInt(out.Data.Account.ID, 10), resp.StatusCode
}
