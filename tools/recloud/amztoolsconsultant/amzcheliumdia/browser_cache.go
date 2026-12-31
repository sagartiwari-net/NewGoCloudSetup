package main

import (
	"net/http"
	"sync"
)

var browserCachePurged sync.Map

// purgeStaleBrowserCache clears the HTTP cache once per panel session and host.
// Older builds could hand out a script written for another host and tell the
// browser to keep it for a year. Cookies and local storage stay, so nobody is
// signed out. This is remembered here and not in a cookie: the Helium extension
// strips every cookie except ct_session, so a marker cookie never comes back.
func purgeStaleBrowserCache(w http.ResponseWriter, r *http.Request) {
	token := sessionTokenFromRequest(r)
	if token == "" {
		return
	}
	if _, done := browserCachePurged.LoadOrStore(r.Host+"\n"+token, true); done {
		return
	}
	w.Header().Set("Clear-Site-Data", `"cache"`)
}

// extensionStrippedCookies reports the extension's request rule: a page that
// arrives with ct_session and nothing else.
func extensionStrippedCookies(r *http.Request) bool {
	cookies := r.Cookies()
	return len(cookies) == 1 && cookies[0].Name == "ct_session"
}
