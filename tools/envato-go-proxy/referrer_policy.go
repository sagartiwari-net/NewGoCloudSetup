package main

import "strings"

// Envato's image CDN (elements-resized.envatousercontent.com) answers 403 to browsers whose Referer is a
// *.prideseotools.com page, so Tanveer's thumbnails never loaded while upays.in, toolwaly.com and a request with
// no Referer all got 200. The pages now send the Referer only to our own host (same-origin); the browser's direct
// requests to the CDN carry none. Requests to this proxy keep theirs, so nothing the proxy relies on changes.
const referrerPolicy = "same-origin"

const referrerMeta = `<meta name="referrer" content="` + referrerPolicy + `">`

// withReferrerMeta puts the meta tag first in <head>, so a later tag of the page does not undo it.
func withReferrerMeta(html string) string {
	low := strings.ToLower(html)
	if i := strings.Index(low, "<head>"); i >= 0 {
		return html[:i+len("<head>")] + referrerMeta + html[i+len("<head>"):]
	}
	if i := strings.Index(low, "<body>"); i >= 0 {
		return html[:i] + referrerMeta + html[i:]
	}
	return referrerMeta + html
}
