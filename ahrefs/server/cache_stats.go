package main

import (
	"net/http"
)

func (s *server) handleCacheStats(w http.ResponseWriter, r *http.Request) {
	if s.fileCache == nil {
		writeJSON(w, http.StatusOK, map[string]any{"enabled": false})
		return
	}
	writeJSON(w, http.StatusOK, s.fileCache.Stats())
}
