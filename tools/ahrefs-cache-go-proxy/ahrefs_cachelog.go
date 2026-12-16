package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Phase 1 discovery: observe-only. Records every non-asset upstream response so we
// can decide which endpoints are safe and worthwhile to cache. Never alters traffic.

const cacheLogDir = "cache-log"
const cacheLogMaxBody = 1 << 20

type cacheLogKeyStat struct {
	Hits     int
	Users    map[string]struct{}
	RespHash map[string]struct{}
}

type cacheLogPathStat struct {
	Method   string
	Path     string
	Count    int
	Bytes    int64
	MaxBytes int
	Statuses map[int]int
	CType    string
	Keys     map[string]*cacheLogKeyStat
}

var (
	cacheLogMu    sync.Mutex
	cacheLogStats = map[string]*cacheLogPathStat{}
)

func cacheLogCaptureBody(r *http.Request) []byte {
	if r.Method != http.MethodPost && r.Method != http.MethodPut {
		return nil
	}
	if r.Body == nil {
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(r.Body, cacheLogMaxBody+1))
	r.Body.Close()
	if err != nil {
		b = nil
	}
	r.Body = io.NopCloser(bytes.NewReader(b))
	if len(b) > cacheLogMaxBody {
		return nil
	}
	return b
}

func shortHash(parts ...[]byte) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write(p)
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func cacheLogRecord(r *http.Request, status int, contentType string, respBody, reqBody []byte, user string) {
	if os.Getenv("CACHE_LOG_BODIES") != "1" {
		return // discovery log for local testing only: on the server it would grow forever and hold user lookups
	}
	path := r.URL.Path
	key := shortHash([]byte(r.Method), []byte(r.URL.RawQuery), []byte(path), reqBody)
	respHash := shortHash(respBody)
	statKey := r.Method + " " + path

	cacheLogMu.Lock()
	ps := cacheLogStats[statKey]
	if ps == nil {
		ps = &cacheLogPathStat{Method: r.Method, Path: path, Statuses: map[int]int{}, Keys: map[string]*cacheLogKeyStat{}}
		cacheLogStats[statKey] = ps
	}
	ps.Count++
	ps.Bytes += int64(len(respBody))
	if len(respBody) > ps.MaxBytes {
		ps.MaxBytes = len(respBody)
	}
	ps.Statuses[status]++
	ps.CType = contentType
	ks := ps.Keys[key]
	if ks == nil {
		ks = &cacheLogKeyStat{Users: map[string]struct{}{}, RespHash: map[string]struct{}{}}
		ps.Keys[key] = ks
	}
	ks.Hits++
	ks.Users[user] = struct{}{}
	ks.RespHash[respHash] = struct{}{}
	cacheLogMu.Unlock()

	if os.Getenv("CACHE_LOG_BODIES") == "1" && strings.HasPrefix(path, "/v4/") && status == 200 {
		_ = os.MkdirAll(filepath.Join(cacheLogDir, "bodies"), 0o755)
		name := strings.ReplaceAll(strings.TrimPrefix(path, "/v4/"), "/", "_") + "_" + key + "_" + respHash
		_ = os.WriteFile(filepath.Join(cacheLogDir, "bodies", name+".json"), respBody, 0o644)
	}
	q := r.URL.RawQuery
	if len(q) > 400 {
		q = q[:400]
	}
	rb := string(reqBody)
	if len(rb) > 400 {
		rb = rb[:400]
	}
	line, _ := json.Marshal(map[string]any{
		"ts": time.Now().UTC().Format(time.RFC3339), "m": r.Method, "path": path, "q": q,
		"body": rb, "key": key, "status": status, "ctype": contentType,
		"size": len(respBody), "resp": respHash, "user": user,
	})
	_ = os.MkdirAll(cacheLogDir, 0o755)
	f, err := os.OpenFile(filepath.Join(cacheLogDir, "requests-"+time.Now().Format("20060102")+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err == nil {
		f.Write(append(line, '\n'))
		f.Close()
	}
}

func cacheStatsHandler(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if (host != "127.0.0.1" && host != "::1") || r.Header.Get("X-Forwarded-For") != "" {
		http.NotFound(w, r)
		return
	}
	type row struct {
		Endpoint      string      `json:"endpoint"`
		Count         int         `json:"count"`
		UniqueKeys    int         `json:"unique_keys"`
		RepeatPct     float64     `json:"repeat_pct"`
		AvgBytes      int64       `json:"avg_bytes"`
		MaxBytes      int         `json:"max_bytes"`
		TotalMB       float64     `json:"total_mb"`
		CType         string      `json:"content_type"`
		Statuses      map[int]int `json:"statuses"`
		KeysMultiUser int         `json:"keys_seen_by_multiple_users"`
		KeysVaryResp  int         `json:"keys_with_varying_response"`
	}
	cacheLogMu.Lock()
	rows := make([]row, 0, len(cacheLogStats))
	for _, ps := range cacheLogStats {
		rr := row{Endpoint: ps.Method + " " + ps.Path, Count: ps.Count, UniqueKeys: len(ps.Keys),
			MaxBytes: ps.MaxBytes, TotalMB: float64(ps.Bytes) / (1 << 20), CType: ps.CType, Statuses: ps.Statuses}
		if ps.Count > 0 {
			rr.AvgBytes = ps.Bytes / int64(ps.Count)
			rr.RepeatPct = float64(ps.Count-len(ps.Keys)) * 100 / float64(ps.Count)
		}
		for _, ks := range ps.Keys {
			if len(ks.Users) > 1 {
				rr.KeysMultiUser++
			}
			if len(ks.RespHash) > 1 {
				rr.KeysVaryResp++
			}
		}
		rows = append(rows, rr)
	}
	cacheLogMu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].TotalMB > rows[j].TotalMB })
	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(rows)
}

func cacheLogSkipCType(ct string) bool {
	ct = strings.ToLower(ct)
	return strings.HasPrefix(ct, "image/") || strings.HasPrefix(ct, "font/") || strings.Contains(ct, "text/css") || strings.Contains(ct, "javascript")
}

// ahrefsSwitchContext returns ~100 chars around the first account-wall phrase (diagnostics only).
func ahrefsSwitchContext(lower string) string {
	best := -1
	for _, p := range []string{"sign in to ahrefs", "sign in to your account", "suspicious activity", "suspicious_activity",
		"temporarily restricted", "potential violations", "domain not verified", "only check verified domains",
		"subscribe to a premium plan", "verify ownership", "see pricing", "see_pricing", "/user/login"} {
		if i := strings.Index(lower, p); i >= 0 && (best < 0 || i < best) {
			best = i
		}
	}
	if best < 0 {
		return ""
	}
	lo, hi := best-100, best+120
	if lo < 0 {
		lo = 0
	}
	if hi > len(lower) {
		hi = len(lower)
	}
	return lower[lo:hi]
}
