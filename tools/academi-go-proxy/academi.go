package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"html"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Only the site's own scripts run: no ad trackers or support chat signed in as the account owner.
const scriptPolicy = "script-src 'self' 'unsafe-inline' 'unsafe-eval' blob:"

// Hides links to the owner's pages, and keeps links written with the site's full address on our host.
const pageExtras = `<style>a[href^="/dashboard/billing"],a[href^="/dashboard/account"],a[href^="/dashboard/settings"],a[href^="/dashboard/api"],.tm-hide,a[href="/pricing"],a[href^="/team"]{display:none!important}</style>` +
	`<script>document.addEventListener('click',function(e){var a=e.target&&e.target.closest&&e.target.closest('a[href^="https://academi.cx"]');if(a)a.href=a.href.replace('https://academi.cx',location.origin)},true);` +
	`(function(){var w=/^(Share|Sign out|Upgrade|Upgrade to Pro|Upgrade to humanize)\W*$/;function run(){document.querySelectorAll('button,[role=menuitem]').forEach(function(b){if(w.test((b.textContent||'').trim()))b.classList.add('tm-hide')})}` +
	`addEventListener('load',function(){setTimeout(function(){run();new MutationObserver(run).observe(document.body,{childList:true,subtree:true})},300)})})()</script>`

func underPath(path string, roots ...string) bool {
	for _, b := range roots {
		if path == b || strings.HasPrefix(path, b+"/") {
			return true
		}
	}
	return false
}

// silentPath: usage tracking, which would file every customer under the account owner.
func silentPath(path string) bool { return underPath(path, "/ingest", "/monitoring") }

// pathBlocked keeps the owner's pages shut. Under /api/ only what the tool itself uses is open.
func pathBlocked(method, path string) bool {
	path = strings.TrimSuffix(path, "/")
	if strings.HasPrefix(path, "/api/") || path == "/api" {
		if path == "/api/auth/get-session" {
			return false
		}
		if strings.HasSuffix(path, "/share") {
			return true // makes a public link, which outsiders could not open on our address
		}
		return !underPath(path, "/api/checks", "/api/files", "/api/humanize")
	}
	return underPath(path, "/dashboard/billing", "/dashboard/account", "/dashboard/settings", "/dashboard/api", "/dashboard/welcome",
		"/team", "/cms-api", "/next", "/login", "/register", "/pricing", "/affiliate", "/developer-api", "/forgot-password", "/reset-password", "/verify-email")
}

// accountCookieHeader reads a cookie export (JSON list) or a plain "a=b; c=d" line. Counters of
// analytics are left out.
func accountCookieHeader(raw string) string {
	raw = strings.TrimSpace(raw)
	type entry struct {
		Name  string `json:"name"`
		Value string `json:"value"`
	}
	var list []entry
	if strings.HasPrefix(raw, "{") {
		var wrap struct {
			Cookies []entry `json:"cookies"`
		}
		_ = json.Unmarshal([]byte(raw), &wrap)
		list = wrap.Cookies
	} else if strings.HasPrefix(raw, "[") {
		_ = json.Unmarshal([]byte(raw), &list)
	} else {
		for _, part := range strings.Split(strings.TrimPrefix(raw, "Cookie:"), ";") {
			if k, v, ok := strings.Cut(strings.TrimSpace(part), "="); ok {
				list = append(list, entry{k, v})
			}
		}
	}
	var out []string
	for _, e := range list {
		n := strings.TrimSpace(e.Name)
		if n == "" || strings.HasPrefix(n, "ax_") || strings.HasPrefix(n, "ph_") || strings.HasPrefix(n, "intercom-") ||
			(strings.HasPrefix(n, "_") && !strings.HasPrefix(n, "__")) || strings.ContainsAny(e.Value, "\r\n;") {
			continue
		}
		out = append(out, n+"="+e.Value)
	}
	return strings.Join(out, "; ")
}

// ── login state and the owner's identity ──

const (
	loginUnknown = iota
	loginAlive
	loginDead
)

type loginCheck struct {
	state       int
	cookie      [32]byte
	at          time.Time
	email, name string
}

var (
	loginMu     sync.Mutex
	loginChecks = map[int]loginCheck{}
)

// forgetLoginState makes the next page ask again. The owner's e-mail and name stay known for hiding.
func forgetLoginState(id int) {
	loginMu.Lock()
	if k, ok := loginChecks[id]; ok {
		k.at = time.Time{}
		loginChecks[id] = k
	}
	loginMu.Unlock()
}

// sessionOwner: the site answers null without a login.
func sessionOwner(body []byte) (email, name string) {
	var s struct {
		User struct {
			Email string `json:"email"`
			Name  string `json:"name"`
		} `json:"user"`
	}
	_ = json.Unmarshal(body, &s)
	return s.User.Email, s.User.Name
}

func loginState(c Config, acc ToolAccount, cookie string) int {
	sum := sha256.Sum256([]byte(cookie))
	loginMu.Lock()
	known, ok := loginChecks[acc.ID]
	loginMu.Unlock()
	if ok && known.cookie == sum && time.Since(known.at) < 2*time.Minute {
		return known.state
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.TargetURL+"/api/auth/get-session", nil)
	if err != nil {
		return loginUnknown
	}
	req.Header.Set("User-Agent", c.UserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", cookie)
	resp, err := upstreamHTTPClient(acc.Proxy).Do(req)
	if err != nil {
		log.Printf("[LOGIN] account=%d check failed: %v", acc.ID, err)
		return loginUnknown
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil || resp.StatusCode != http.StatusOK || !json.Valid(body) {
		log.Printf("[LOGIN] account=%d check status=%d", acc.ID, resp.StatusCode)
		return loginUnknown
	}
	next := loginCheck{state: loginDead, cookie: sum, at: time.Now()}
	if next.email, next.name = sessionOwner(body); next.email != "" {
		next.state = loginAlive
	}
	log.Printf("[LOGIN] account=%d alive=%v", acc.ID, next.state == loginAlive)
	loginMu.Lock()
	loginChecks[acc.ID] = next
	loginMu.Unlock()
	return next.state
}

// hideSession keeps the login token, address and identity of the owner out of the page.
func hideSession(body []byte, user string) []byte {
	var v map[string]map[string]any
	if json.Unmarshal(body, &v) != nil || v == nil {
		if bytes.Equal(bytes.TrimSpace(body), []byte("null")) {
			return body
		}
		return []byte("null")
	}
	for _, part := range v {
		for key := range part {
			switch key {
			case "token", "ipAddress", "userAgent":
				part[key] = ""
			case "email":
				part[key] = "member@academi.local"
			case "name":
				part[key] = shownName(user)
			case "image":
				part[key] = nil
			}
		}
	}
	out, err := json.Marshal(v)
	if err != nil {
		return []byte("null")
	}
	return out
}

var avatarLetter = regexp.MustCompile(`(bg-navy text-sm font-semibold text-white">)[^<]{1,2}(</span>)`)

// shownName is what the page calls the person using it.
func shownName(user string) string {
	if user = strings.TrimSpace(strings.TrimLeft(user, "$")); user != "" { // "$" has a meaning in page data
		return user
	}
	return "Member"
}

// hideOwner puts the customer's own username where the page names the owner of the shared login.
// Any other mention of the owner's e-mail keeps its length, because long texts state theirs.
func hideOwner(body []byte, accountID int, user string) []byte {
	loginMu.Lock()
	k := loginChecks[accountID]
	loginMu.Unlock()
	swap := func(old, shown string) {
		if len(old) < 2 {
			return
		}
		inJSON := func(s string) string { b, _ := json.Marshal(s); return string(b[1 : len(b)-1]) }
		for _, q := range [][3]string{
			{`"`, `"`, inJSON(shown)}, {`\"`, `\"`, inJSON(inJSON(shown))}, {">", "<", html.EscapeString(shown)},
		} {
			body = bytes.ReplaceAll(body, []byte(q[0]+old+q[1]), []byte(q[0]+q[2]+q[1]))
		}
	}
	swap(k.name, shownName(user))
	if k.email != "" {
		swap(k.email, "Member")
		mask := strings.Repeat("x", len(k.email))
		if at := strings.IndexByte(k.email, '@'); at > 0 {
			mask = strings.Repeat("x", at) + "@" + strings.Repeat("x", len(k.email)-at-1)
		}
		body = bytes.ReplaceAll(body, []byte(k.email), []byte(mask))
	}
	first := []rune(shownName(user))[:1]
	return avatarLetter.ReplaceAll(body, []byte("${1}"+html.EscapeString(strings.ToUpper(string(first)))+"${2}"))
}

// ── uploads ──

// The site hands out a one-time storage address for each file. Storage accepts only the site's own
// pages, so the browser sends the file here and it goes on to that address.
const uploadPrefix = "/__tm_upload/"

type uploadTarget struct {
	url, owner string
	at         time.Time
}

var (
	uploadMu sync.Mutex
	uploads  = map[string]uploadTarget{}
)

func addUpload(target, owner string) string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	id := hex.EncodeToString(buf)
	uploadMu.Lock()
	defer uploadMu.Unlock()
	for k, u := range uploads {
		if time.Since(u.at) > time.Hour {
			delete(uploads, k)
		}
	}
	uploads[id] = uploadTarget{target, owner, time.Now()}
	return uploadPrefix + id
}

func serveUpload(w http.ResponseWriter, r *http.Request, c Config, owner string) {
	uploadMu.Lock()
	u, ok := uploads[strings.TrimPrefix(r.URL.Path, uploadPrefix)]
	uploadMu.Unlock()
	if !ok || u.owner != owner || r.Method != http.MethodPut {
		http.NotFound(w, r)
		return
	}
	if r.ContentLength < 0 || r.ContentLength > maxUpload {
		http.Error(w, "too large", http.StatusRequestEntityTooLarge)
		return
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodPut, u.url, http.MaxBytesReader(w, r.Body, maxUpload))
	if err != nil {
		http.Error(w, "upload error", http.StatusBadGateway)
		return
	}
	req.ContentLength = r.ContentLength
	req.Header.Set("Content-Type", r.Header.Get("Content-Type"))
	req.Header.Set("Origin", c.TargetURL)
	req.Header.Set("User-Agent", c.UserAgent)
	resp, err := upstreamHTTPClient("").Do(req)
	if err != nil {
		log.Printf("[UPLOAD] failed: %s", strings.ReplaceAll(err.Error(), u.url, "storage"))
		http.Error(w, "upload error", http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	log.Printf("[UPLOAD] %d bytes status=%d", r.ContentLength, resp.StatusCode)
	w.WriteHeader(resp.StatusCode)
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<16))
}

const maxUpload = 55 << 20

func absoluteUpload(target string) bool {
	u, err := url.Parse(target)
	return err == nil && u.Scheme == "https" && u.Host != ""
}

var idInPath = regexp.MustCompile(`^/(?:api|dashboard)/(?:checks|files|humanizations|humanize/history|humanize)/([^/]+)`)

func logPath(path string) string {
	if m := idInPath.FindStringSubmatch(path); m != nil && path != "/api/humanize/upload" {
		return strings.Replace(path, m[1], shortID(m[1]), 1)
	}
	return path
}

func shortID(id string) string {
	if len(id) > 6 {
		return id[:6] + "…"
	}
	return id
}

// billedCall: work that uses up the shared plan. A report page can also order a Turnitin report or a
// rewrite for a paper that was already checked.
var billedFileCall = regexp.MustCompile(`^/api/files/[^/]+/(similarity|humanize)$`)

func billedCall(method, path string) bool {
	path = strings.TrimSuffix(path, "/")
	return method == http.MethodPost && (path == "/api/checks" || path == "/api/humanize" || billedFileCall.MatchString(path))
}

// followToStorage fetches a report the site keeps in file storage, which browsers on our address
// could not read themselves.
func followToStorage(r *http.Request, c Config, resp *http.Response) (*http.Response, bool) {
	loc := resp.Header.Get("Location")
	if r.Method != http.MethodGet || resp.StatusCode < 300 || resp.StatusCode > 399 || !strings.HasPrefix(r.URL.Path, "/api/files/") ||
		!absoluteUpload(loc) || strings.HasPrefix(loc, c.TargetURL+"/") {
		return nil, false
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, loc, nil)
	if err != nil {
		return nil, false
	}
	req.Header.Set("User-Agent", c.UserAgent)
	stored, err := upstreamHTTPClient("").Do(req)
	if err != nil {
		log.Printf("[STORAGE] failed: %s", strings.ReplaceAll(err.Error(), loc, "storage"))
		return nil, false
	}
	return stored, true
}
