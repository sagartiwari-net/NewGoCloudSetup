package main

import (
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"

	"ahrefs-bar-api/filecache"
)

func (s *server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	if s.fileCache == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, http.StatusOK, s.fileCache.Stats())
}

func (s *server) handleCacheEntries(w http.ResponseWriter, r *http.Request) {
	if !allowBarCacheAdmin(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	if s.fileCache == nil || !s.fileCache.Enabled() {
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": false, "items": []any{}, "next_cursor": "",
		})
		return
	}
	kind, ok := parseCacheKind(r.URL.Query().Get("kind"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "kind must be url or keyword"})
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	q := strings.TrimSpace(r.URL.Query().Get("q"))
	country := strings.TrimSpace(r.URL.Query().Get("country"))

	// Exact lookup path — O(1), never walks shards.
	if q != "" {
		key := ""
		if kind == filecache.KindURL {
			key = filecache.ResolveURLQuery(q)
		} else {
			key = filecache.ResolveKeywordQuery(q, country)
		}
		if key == "" {
			writeJSON(w, http.StatusOK, map[string]any{
				"enabled": true, "mode": "lookup", "items": []any{}, "next_cursor": "",
			})
			return
		}
		m, found, err := s.fileCache.Lookup(kind, key)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "lookup_failed"})
			return
		}
		items := []any{}
		if found && m != nil {
			items = append(items, m)
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled": true, "mode": "lookup", "items": items, "next_cursor": "", "key": key,
		})
		return
	}

	items, next, err := s.fileCache.ListPage(kind, r.URL.Query().Get("cursor"), limit)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"enabled":     true,
		"mode":        "browse",
		"items":       items,
		"next_cursor": next,
	})
}

func (s *server) handleCacheDelete(w http.ResponseWriter, r *http.Request) {
	if !allowBarCacheAdmin(r) {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "forbidden"})
		return
	}
	if s.fileCache == nil || !s.fileCache.Enabled() {
		writeJSON(w, http.StatusOK, map[string]any{"deleted": false, "enabled": false})
		return
	}
	kind, ok := parseCacheKind(r.URL.Query().Get("kind"))
	if !ok {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "kind must be url or keyword"})
		return
	}
	key := strings.TrimSpace(r.URL.Query().Get("key"))
	hexed := strings.TrimSpace(r.URL.Query().Get("hex"))
	shard := strings.TrimSpace(r.URL.Query().Get("shard"))
	country := strings.TrimSpace(r.URL.Query().Get("country"))

	var deleted bool
	var err error
	if key != "" {
		if kind == filecache.KindURL {
			key = filecache.ResolveURLQuery(key)
		} else if !strings.ContainsRune(key, 0) {
			key = filecache.ResolveKeywordQuery(key, country)
		}
		deleted, err = s.fileCache.Delete(kind, key)
	} else if hexed != "" && shard != "" {
		deleted, err = s.fileCache.DeleteHex(kind, shard, hexed)
	} else {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "key or shard+hex required"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "delete_failed"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted, "enabled": true})
}

func parseCacheKind(raw string) (filecache.Kind, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "url", "domain", "domains":
		return filecache.KindURL, true
	case "keyword", "keywords", "kw":
		return filecache.KindKeyword, true
	default:
		return "", false
	}
}

// allowBarCacheAdmin: localhost panel→bar, or shared admin token header.
func allowBarCacheAdmin(r *http.Request) bool {
	tok := strings.TrimSpace(os.Getenv("AHREFS_BAR_ADMIN_TOKEN"))
	if tok != "" && subtleConstantTimeEq(r.Header.Get("X-TM-Bar-Admin"), tok) {
		return true
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	return host == "127.0.0.1" || host == "::1" || host == "localhost"
}

func subtleConstantTimeEq(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}
