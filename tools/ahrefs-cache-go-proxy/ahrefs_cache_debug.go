package main

// On-demand look at why a request did or did not come from the cache. It logs only while the file
// "cache-debug" next to the app is less than 30 minutes old, so it cannot be left on by mistake:
//   touch /www/wwwroot/gt4rents.com/neref/cache-debug

import (
	"log"
	"net/http"
	"os"
	"regexp"
	"time"
)

const tmCacheDebugFile = "cache-debug"

var tmSignatureRe = regexp.MustCompile(`(\\*"signature\\*"\s*:\s*\\*")[^"\\]+`)

// tmCacheDebugInput is what the key is made of (query and body), with report signatures cut out.
func tmCacheDebugInput(r *http.Request, body []byte) string {
	in := r.URL.Query().Encode()
	if q := r.URL.Query().Get("input"); q != "" && len(r.URL.Query()) == 1 {
		in = q
	}
	if len(body) > 0 {
		in += " body=" + string(body)
	}
	in = tmSignatureRe.ReplaceAllString(in, "${1}…")
	if len(in) > 1500 {
		in = in[:1500]
	}
	return in
}

func tmCacheDebug(r *http.Request, body []byte, lk acLookup, user string, account int) {
	st, err := os.Stat(tmCacheDebugFile)
	if err != nil || time.Since(st.ModTime()) > 30*time.Minute || acInst == nil || lk.class == "" {
		return
	}
	log.Printf("[CACHE-KEY] saved=%v fresh=%v key=%x user=%s account=%d host=%s %s %s",
		acInst.Has(lk.class, lk.key), lk.fresh, lk.key[:6], user, account, r.Host, r.URL.Path, tmCacheDebugInput(r, body))
}
