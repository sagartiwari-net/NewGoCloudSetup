package main

// Shared-store door for the one-click Ahrefs proxy on the same machine.
// The filecache must have exactly one owner process (it keeps whole shards in memory and rewrites them),
// so the proxy never opens the folder itself: it reads and writes through Bar, here.
// Off unless AHREFS_BAR_STORE_SECRET is set; loopback only; anything that came through nginx is refused.

import (
	"crypto/subtle"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"strings"

	"ahrefs-bar-api/filecache"
)

type internalStoreReq struct {
	Kind    string          `json:"kind"`
	Key     string          `json:"key"`
	Payload json.RawMessage `json:"payload,omitempty"`
	Source  string          `json:"source,omitempty"`
}

func (s *server) registerInternalStore(mux *http.ServeMux) {
	secret := strings.TrimSpace(os.Getenv("AHREFS_BAR_STORE_SECRET"))
	if len(secret) < 16 {
		return
	}
	guard := func(h func(http.ResponseWriter, internalStoreReq)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			host, _, _ := net.SplitHostPort(r.RemoteAddr)
			ip := net.ParseIP(host)
			if ip == nil || !ip.IsLoopback() || r.Header.Get("X-Forwarded-For") != "" || r.Header.Get("X-Real-IP") != "" ||
				subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Store-Secret")), []byte(secret)) != 1 {
				http.NotFound(w, r)
				return
			}
			var in internalStoreReq
			if r.Method != http.MethodPost || json.NewDecoder(io.LimitReader(r.Body, 4<<20)).Decode(&in) != nil ||
				in.Key == "" || (in.Kind != string(filecache.KindURL) && in.Kind != string(filecache.KindKeyword)) || !s.fileCache.Enabled() {
				http.Error(w, "bad request", http.StatusBadRequest)
				return
			}
			h(w, in)
		}
	}
	mux.HandleFunc("/internal/store/get", guard(func(w http.ResponseWriter, in internalStoreReq) {
		rec, ok, err := s.fileCache.Get(filecache.Kind(in.Kind), in.Key)
		if err != nil {
			http.Error(w, "store error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"found": ok, "record": rec})
	}))
	mux.HandleFunc("/internal/store/put", guard(func(w http.ResponseWriter, in internalStoreReq) {
		if err := s.fileCache.Put(filecache.Kind(in.Kind), in.Key, in.Payload, in.Source); err != nil {
			http.Error(w, "store error", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
}
