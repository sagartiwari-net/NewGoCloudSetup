package main

import (
	"encoding/json"
	"regexp"
)

// wrapHeliumCheckLogin makes the members.helium10.com login answer readable by
// the current Helium app. members returns {"logged":true,...}, but the app calls
// the pacvue URL (which we remap to members) and reads response.data. Without
// "data" it sees undefined, never asks for /api/v1/site/token, and Black Box
// stays on the loading skeleton forever although the cookie is alive.
// The flat fields stay too: the extension and older bundles read those.
func wrapHeliumCheckLogin(body []byte) []byte {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(body, &fields); err != nil {
		return body
	}
	if _, ok := fields["logged"]; !ok {
		return body
	}
	if _, ok := fields["data"]; ok {
		return body
	}
	fields["data"] = json.RawMessage(body)
	out, err := json.Marshal(fields)
	if err != nil {
		return body
	}
	return out
}

// After one failed check-login, Helium's core sets a flag and swaps the fetcher
// for a promise that never settles, so the page hangs even when a later check
// would succeed. The minified names change with every Helium release, so these
// match the shape of the code instead of the names.
var (
	h10LockoutFetch     = regexp.MustCompile(`([\w$]+)=>[\w$]+\?new Promise\(\(\)=>\{\}\):([\w$]+)\.get\(\)`)
	h10LockoutRejected  = regexp.MustCompile(`rejected:\(\)=>\{[\w$]+\|\|\([\w$]+=!0,([\w$]+)\(\)\)\}`)
	h10LockoutFulfilled = regexp.MustCompile(`fulfilled:\(\{result:([\w$]+)\}\)=>\{!([\w$]+)\.logged&&![\w$]+&&\([\w$]+=!0,([\w$]+)\(\),([\w$]+)\(\)\)\}`)
)

func dropHeliumLoginLockout(body []byte) []byte {
	body = h10LockoutFetch.ReplaceAll(body, []byte("${1}=>${2}.get()"))
	body = h10LockoutRejected.ReplaceAll(body, []byte("rejected:()=>{${1}()}"))
	return h10LockoutFulfilled.ReplaceAll(body, []byte("fulfilled:({result:${1}})=>{!${2}.logged&&(${3}(),${4}())}"))
}
