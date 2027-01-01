package main

import (
	"log"
	"net/http"
	"strings"
	"time"
)

// An ordinary request ends after two minutes (see the server in main). A big file
// over a slow account proxy needs longer.
const uploadTimeLimit = 30 * time.Minute

// isFileUpload matches the file itself on its way to ChatGPT's file store.
func isFileUpload(r *http.Request) bool {
	return r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/extra-cdn-")
}

func allowLongUpload(w http.ResponseWriter, r *http.Request) {
	if !isFileUpload(r) {
		return
	}
	until := time.Now().Add(uploadTimeLimit)
	rc := http.NewResponseController(w)
	_ = rc.SetReadDeadline(until)
	_ = rc.SetWriteDeadline(until)
}

// logUpload names the result of an upload. No link, file name or account in it.
func logUpload(r *http.Request, resp *http.Response, started time.Time) {
	if isFileUpload(r) {
		log.Printf("[UPLOAD] status=%d bytes=%d took=%s error=%s", resp.StatusCode, r.ContentLength,
			time.Since(started).Round(time.Millisecond), resp.Header.Get("X-Ms-Error-Code"))
	}
}
