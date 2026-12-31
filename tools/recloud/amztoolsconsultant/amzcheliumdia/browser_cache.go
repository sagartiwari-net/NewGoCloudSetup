package main

import "net/http"

// browserCacheVersion: bump to make every browser drop its cached files for this
// host once more. Older builds could hand out a script written for another host
// and tell the browser to keep it for a year.
const browserCacheVersion = "1"

const browserCacheCookie = "tm_h10_cc"

// purgeStaleBrowserCache clears the HTTP cache once per browser and host. Cookies
// and local storage stay, so nobody is signed out.
func purgeStaleBrowserCache(w http.ResponseWriter, r *http.Request, cfg Config) {
	if c, err := r.Cookie(browserCacheCookie); err == nil && c.Value == browserCacheVersion {
		return
	}
	w.Header().Set("Clear-Site-Data", `"cache"`)
	http.SetCookie(w, &http.Cookie{
		Name:     browserCacheCookie,
		Value:    browserCacheVersion,
		Path:     "/",
		MaxAge:   400 * 24 * 3600,
		HttpOnly: true,
		Secure:   cookieSecure(r, cfg),
		SameSite: http.SameSiteLaxMode,
	})
}
