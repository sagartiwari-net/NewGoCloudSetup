package main

import (
	"bytes"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// ChatGPT's page asks for the account's allowance by itself. When it is used up the page locks the
// model picker and sends no message, so no refusal ever reaches moveOnUsageLimit. The same answer is
// read here: the account rests and the customer gets another one.

const usageMoveRetry = time.Minute

func isUsagePath(r *http.Request, path string) bool {
	if r.Method != http.MethodGet || !strings.HasPrefix(path, "/backend-api/") {
		return false
	}
	p := strings.ToLower(path)
	return strings.Contains(p, "usage") || strings.Contains(p, "rate_limit") || strings.Contains(p, "rate-limit")
}

// usageSpent reads the allowance answer. known is false when it has another shape.
// Workspace credits keep an account usable after its windows are full.
func usageSpent(body []byte, now time.Time) (rest time.Duration, spent, known bool) {
	var root map[string]any
	if json.Unmarshal(body, &root) != nil {
		return 0, false, false
	}
	limits := root
	for _, key := range []string{"rate_limit", "rate_limits"} {
		if m, ok := root[key].(map[string]any); ok {
			limits = m
			break
		}
	}
	full := false
	var wait time.Duration
	for _, key := range []string{"primary_window", "secondary_window"} {
		window, ok := limits[key].(map[string]any)
		if !ok {
			continue
		}
		used, ok := window["used_percent"].(float64)
		if !ok {
			continue
		}
		known = true
		if used < 100 {
			continue
		}
		full = true
		if at, ok := window["reset_at"].(float64); ok {
			wait = max(wait, time.Unix(int64(at), 0).Sub(now))
		} else if n, ok := window["reset_after_seconds"].(float64); ok {
			wait = max(wait, time.Duration(min(n, limitRestMax.Seconds()))*time.Second)
		}
	}
	if !known {
		return 0, false, false
	}
	reached, _ := limits["limit_reached"].(bool)
	allowed, hasAllowed := limits["allowed"].(bool)
	if credits, ok := root["credits"].(map[string]any); ok {
		has, _ := credits["has_credits"].(bool)
		unlimited, _ := credits["unlimited"].(bool)
		if has || unlimited {
			return 0, false, true
		}
	}
	if !full && !reached && !(hasAllowed && !allowed) {
		return 0, false, true
	}
	if wait <= 0 {
		wait = limitRestDefault
	}
	return min(max(wait, limitRestMin), limitRestMax), true, true
}

type recentKeys struct {
	mu sync.Mutex
	at map[string]time.Time
}

// first is true once per key and period.
func (k *recentKeys) first(key string, period time.Duration) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := time.Now()
	for old, at := range k.at {
		if now.Sub(at) >= period {
			delete(k.at, old)
		}
	}
	if _, ok := k.at[key]; ok {
		return false
	}
	k.at[key] = now
	return true
}

var (
	usageMoves    = &recentKeys{at: map[string]time.Time{}}
	usageUnknowns = &recentKeys{at: map[string]time.Time{}}
)

// noteUsageAnswer never changes the answer. It only adds the header that makes the page open the
// new account. pageAccount is the account the page's token belongs to.
func noteUsageAnswer(w http.ResponseWriter, r *http.Request, cfg Config, resp *http.Response, acc ToolAccount, pageAccount int, sessionToken, username, path string) {
	if !usesPanelAccountMode(cfg) || acc.ID <= 0 || sessionToken == "" || resp.StatusCode != http.StatusOK || !isUsagePath(r, path) ||
		!strings.Contains(resp.Header.Get("Content-Type"), "json") {
		return
	}
	raw, err := io.ReadAll(upstreamBodyReader(resp))
	resp.Body.Close()
	resp.Header.Del("Content-Encoding")
	resp.Body = io.NopCloser(bytes.NewReader(raw))
	if err != nil {
		return
	}
	rest, spent, known := usageSpent(raw, time.Now())
	if !known {
		if usageUnknowns.first(path, time.Hour) {
			log.Printf("[LIMIT] usage answer has another shape path=%s fields=%s", path, jsonFieldNames(raw))
		}
		return
	}
	if !spent {
		return
	}
	if pageAccount != acc.ID {
		// Opened before the customer was moved: the page only has to be opened again.
		w.Header().Set(accountSwitchHdr, "usage")
		return
	}
	if !usageMoves.first(sessionToken, usageMoveRetry) {
		return
	}
	if moveCustomer(cfg, acc, sessionToken, username, r.Header.Get("Authorization"), rest, "usage_window_full") {
		w.Header().Set(accountSwitchHdr, "usage")
	}
}

// jsonFieldNames lists names only, never values.
func jsonFieldNames(raw []byte) string {
	var root map[string]any
	if json.Unmarshal(raw, &root) != nil {
		return "(not an object)"
	}
	names := []string{}
	for key, value := range root {
		if sub, ok := value.(map[string]any); ok {
			for inner := range sub {
				names = append(names, key+"."+inner)
			}
			continue
		}
		names = append(names, key)
	}
	sort.Strings(names)
	out := strings.Join(names, ",")
	if len(out) > 600 {
		out = out[:600]
	}
	return out
}
