package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

const hixCDNPrefix = "/hix-cdn/"

// Links to the account, plans and history of the shared login.
const hixPageStyle = `<style>a[href*="/app/account"],a[href*="/app/history"],a[href$="/pricing"],a[href*="/pricing?"],a[href$="/sign-in"],a[href$="/sign-up"],a[href$="/developer"]{display:none!important}</style>`

// Only the site's own scripts run: no ad trackers, share bars or Google sign-in box on a customer's page.
const hixScriptPolicy = "script-src 'self' 'unsafe-inline' 'unsafe-eval' blob: https://www.google.com/recaptcha/ https://www.gstatic.com/recaptcha/ https://recaptcha.net/recaptcha/ https://www.recaptcha.net/recaptcha/"

var localePrefix = regexp.MustCompile(`^/(?:_next/data/[^/]+/)?(?:(?:en|de|es|fr|it|pt|ja|ko|ar|nl|pl|da|nb|id|th|tr|ru|tw|zh)(?:/|$))?(?:hixbypass\.com(?:/|$))?`)

// pageBlocked covers pages and endpoints that belong to the account owner. Under /api/ only what the
// tool itself uses is open.
func pageBlocked(path string) bool {
	if strings.HasPrefix(path, "/api/") {
		for _, ok := range []string{"/api/trpc/", "/api/upload", "/api/i18n"} {
			if strings.HasPrefix(path, ok) {
				return false
			}
		}
		return path != "/api/auth/session" && path != "/api/auth/csrf" && path != "/api/auth/providers"
	}
	p := "/" + strings.TrimSuffix(localePrefix.ReplaceAllString(path, ""), ".json")
	p = "/" + strings.Trim(p, "/")
	for _, b := range []string{"/app/account", "/app/history", "/app/refer", "/pricing", "/sign-in", "/sign-in-google", "/sign-up",
		"/forgot-password", "/reset-password", "/developer", "/api-docs", "/business", "/paid-successfully", "/connect"} {
		if p == b || strings.HasPrefix(p, b+"/") {
			return true
		}
	}
	return false
}

// accountCookieHeader reads a cookie export (JSON list) or a plain "a=b; c=d" line. Counters of the
// site's analytics are left out.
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
		if n == "" || n == "g_state" || n == "first-visit-url" || strings.HasPrefix(n, "FP") || (strings.HasPrefix(n, "_") && !strings.HasPrefix(n, "__")) ||
			strings.ContainsAny(e.Value, "\r\n;") {
			continue
		}
		out = append(out, n+"="+e.Value)
	}
	return strings.Join(out, "; ")
}

// ── login state ──

const (
	loginUnknown = iota
	loginAlive
	loginDead
)

type loginCheck struct {
	state  int
	cookie [32]byte
	at     time.Time
}

var (
	loginMu     sync.Mutex
	loginChecks = map[int]loginCheck{}
)

func forgetLoginState(id int) {
	loginMu.Lock()
	delete(loginChecks, id)
	loginMu.Unlock()
}

// sessionLoggedIn: the site answers {} without a login, and a session without an e-mail to a visitor.
func sessionLoggedIn(body []byte) bool {
	var s struct {
		User struct {
			Email string `json:"email"`
		} `json:"user"`
	}
	return json.Unmarshal(body, &s) == nil && s.User.Email != ""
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
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.TargetURL+"/api/auth/session", nil)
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
	if err != nil || resp.StatusCode != http.StatusOK {
		log.Printf("[LOGIN] account=%d check status=%d", acc.ID, resp.StatusCode)
		return loginUnknown
	}
	state := loginDead
	if sessionLoggedIn(body) {
		state = loginAlive
	}
	log.Printf("[LOGIN] account=%d alive=%v", acc.ID, state == loginAlive)
	loginMu.Lock()
	loginChecks[acc.ID] = loginCheck{state, sum, time.Now()}
	loginMu.Unlock()
	return state
}

// ── tRPC calls ──

func trpcProcedures(path string) ([]string, bool) {
	rest, ok := strings.CutPrefix(path, "/api/trpc/")
	if !ok || rest == "" {
		return nil, false
	}
	return strings.Split(rest, ","), true
}

// Everything else that changes something (password, API key, plan, payment, deleting) is refused.
var allowedMutations = map[string]bool{
	"byPass.generate": true, "byPass.check": true, "byPass.retrieval": true, "byPass.feedBack": true,
	"file.fileToText": true, "event.tracking": true,
}

func blockedMutation(procs []string) string {
	for _, p := range procs {
		if !allowedMutations[p] {
			return p
		}
	}
	return ""
}

func isBatch(r *http.Request) bool { return r.URL.Query().Get("batch") == "1" }

// inputWords gives the words of each call in a request, by position.
func inputWords(procs []string, r *http.Request, body []byte) []int {
	out := make([]int, len(procs))
	type input struct {
		JSON struct {
			Text string `json:"text"`
		} `json:"json"`
	}
	inputs := map[string]input{}
	if isBatch(r) {
		_ = json.Unmarshal(body, &inputs)
	} else {
		var one input
		_ = json.Unmarshal(body, &one)
		inputs["0"] = one
	}
	for i, p := range procs {
		if p == "byPass.generate" || p == "byPass.check" {
			out[i] = countWords(inputs[strconv.Itoa(i)].JSON.Text)
		}
	}
	return out
}

func billableWords(procs []string, r *http.Request, body []byte) (n int) {
	for _, w := range inputWords(procs, r, body) {
		n += w
	}
	return n
}

type trpcAnswer struct {
	Result *struct {
		Data struct {
			JSON json.RawMessage `json:"json"`
		} `json:"data"`
	} `json:"result"`
	Error *struct {
		JSON struct {
			Message string `json:"message"`
		} `json:"json"`
	} `json:"error"`
}

func parseAnswers(body []byte) []trpcAnswer {
	var list []trpcAnswer
	if json.Unmarshal(body, &list) == nil {
		return list
	}
	var one trpcAnswer
	if json.Unmarshal(body, &one) == nil {
		return []trpcAnswer{one}
	}
	return nil
}

func answerState(a trpcAnswer) (accepted bool, note string) {
	if a.Error != nil {
		return false, "error: " + a.Error.JSON.Message
	}
	if a.Result == nil {
		return false, "no result"
	}
	var d struct {
		VerificationCode any `json:"verificationCode"`
		Code             int `json:"code"`
	}
	_ = json.Unmarshal(a.Result.Data.JSON, &d)
	if v, isBool := d.VerificationCode.(bool); d.VerificationCode != nil && (!isBool || v) {
		return false, "the site asks for a captcha"
	}
	if d.Code < 0 {
		return false, "code " + strconv.Itoa(d.Code)
	}
	return true, "ok"
}

// chargedWords counts only calls the site accepted.
func chargedWords(procs []string, r *http.Request, body, answer []byte) (n int) {
	answers := parseAnswers(answer)
	for i, w := range inputWords(procs, r, body) {
		if w > 0 && i < len(answers) {
			if ok, _ := answerState(answers[i]); ok {
				n += w
			}
		}
	}
	return n
}

func trpcOutcome(answer []byte) string {
	var notes []string
	for _, a := range parseAnswers(answer) {
		_, note := answerState(a)
		notes = append(notes, note)
	}
	return strings.Join(notes, ", ")
}

func trpcError(procs []string, r *http.Request, msg string) string {
	one := map[string]any{"error": map[string]any{"json": map[string]any{
		"message": msg, "code": -32003, "data": map[string]any{"code": "FORBIDDEN", "httpStatus": 403}}}}
	var v any = one
	if isBatch(r) {
		list := make([]any, len(procs))
		for i := range list {
			list[i] = one
		}
		v = list
	}
	b, _ := json.Marshal(v)
	return string(b)
}

// Answers of these calls hold other customers' texts or the owner's billing.
var emptyAnswers = map[string]string{
	"byPass.historyList":    `{"result":{"data":{"json":{"list":[],"count":0}}}}`,
	"subLog.customerPortal": `{"result":{"data":{"json":null}}}`,
}

func hideSharedHistory(procs []string, r *http.Request, body []byte) []byte {
	if !isBatch(r) {
		if empty, ok := emptyAnswers[procs[0]]; ok && len(procs) == 1 {
			return []byte(empty)
		}
		return body
	}
	hit := false
	for _, p := range procs {
		_, ok := emptyAnswers[p]
		hit = hit || ok
	}
	if !hit {
		return body
	}
	var list []json.RawMessage
	if json.Unmarshal(body, &list) != nil || len(list) != len(procs) {
		return []byte(trpcError(procs, r, "This option is not available here."))
	}
	for i, p := range procs {
		if empty, ok := emptyAnswers[p]; ok {
			list[i] = json.RawMessage(empty)
		}
	}
	out, _ := json.Marshal(list)
	return out
}

var nameField = regexp.MustCompile(`("(?:name|firstName|lastName)"\s*:\s*)"[^"]*"`)

func hideOwnerName(body []byte) []byte {
	return nameField.ReplaceAll(body, []byte(`${1}"Member"`))
}

// hideOwnerNames changes only the answers of user.find: other answers carry names the page needs.
func hideOwnerNames(procs []string, r *http.Request, body []byte) []byte {
	if !isBatch(r) {
		if procs[0] == "user.find" {
			return hideOwnerName(body)
		}
		return body
	}
	var list []json.RawMessage
	if json.Unmarshal(body, &list) != nil || len(list) != len(procs) {
		return body
	}
	hit := false
	for i, p := range procs {
		if p == "user.find" {
			list[i], hit = hideOwnerName(list[i]), true
		}
	}
	if !hit {
		return body
	}
	out, _ := json.Marshal(list)
	return out
}

var emailField = regexp.MustCompile(`("email"\s*:\s*)"[^"]*"`)

// hideAccount keeps the shared login's e-mail out of the customer's browser. It must not be empty:
// the page treats a login without an e-mail as a visitor.
func hideAccount(body []byte) []byte {
	return emailField.ReplaceAll(body, []byte(`${1}"member@hixbypass.local"`))
}
