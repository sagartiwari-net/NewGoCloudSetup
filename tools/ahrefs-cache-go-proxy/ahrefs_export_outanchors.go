package main

// Free "this page" export for Outgoing anchors (seLinkedAnchors, POST, External) and Internal anchors
// (the same API call with GET, link_kind Internal, Backlinks tab).

import (
	"encoding/json"
	"net/url"
	"strings"
)

var oaHeader = []string{"Anchor text", "Linked domains", "Linked pages", "Links from target", "Dofollow", "First seen"}

var oaHeaderInt = []string{"Anchor text", "Linked pages", "Links from target", "Dofollow", "First seen"}

var oaFields = [][2]string{
	{"anchor", "Any|Backlink|source|link|link info|anchor"}, {"domains", "Uniq|Backlink|target|domain name|root domain hash"},
	{"pages", "Uniq|Backlink|target|url|URL"}, {"links", "Count|Backlink|source|link|id"},
	{"dofl", "CountIf|Backlink|source|link|link info|is dofollow"}, {"first", "Direct|Backlink|source|group|crawl|first seen"},
}

var oaFieldsInt = [][2]string{
	{"anchor", "Any|Backlink|source|link|link info|anchor"}, {"pages", "Uniq|Backlink|target|url|URL"},
	{"links", "Count|Backlink|source|link|id"}, {"dofl", "CountIf|Backlink|source|link|link info|is dofollow"},
	{"first", "Direct|Backlink|source|group|crawl|first seen"},
}

func oaCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	input, header, fields := q.Get("_body"), oaHeader, oaFields
	if input == "" { // GET: Internal anchors
		src, err := url.Parse(q.Get("src"))
		if err != nil {
			return nil, false
		}
		input = src.Query().Get("input")
	}
	var rq struct {
		Kind string `json:"link_kind"`
		Dir  string `json:"linksDir"`
	}
	if json.Unmarshal([]byte(input), &rq) != nil {
		return nil, false
	}
	switch {
	case rq.Kind == "External" && q.Get("_body") != "":
	case rq.Kind == "Internal" && rq.Dir == "backlinks" && q.Get("_body") == "":
		header, fields = oaHeaderInt, oaFieldsInt // only the Backlinks tab of Internal anchors is verified
	case rq.Kind == "Internal" && rq.Dir == "outlinks" && q.Get("_body") != "": // Outgoing anchors, Internal tab
		header, fields = oaHeaderInt, oaFieldsInt
	default:
		return nil, false
	}
	ix, n, good := rdIndexFor([]byte(input), fields)
	if !good {
		return nil, false
	}
	var top []json.RawMessage
	var d struct {
		Rows [][]any `json:"rows"`
	}
	if json.Unmarshal(body, &top) != nil || len(top) != 2 || json.Unmarshal(top[1], &d) != nil || len(d.Rows) == 0 {
		return nil, false
	}
	recs := [][]string{header}
	for _, r := range d.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
		date := func(k string) string { s, f := okDate(okStr(g(k))); ok = ok && f; return s }
		a := okStr(g("anchor"))
		if a != "" && strings.ContainsRune("\t\r", rune(a[0])) {
			return nil, false
		}
		if a != "" && strings.ContainsRune("=+-@", rune(a[0])) {
			a = "'" + a
		}
		rec := []string{a, num("domains"), num("pages"), num("links"), num("dofl"), date("first")}
		if len(header) == len(oaHeaderInt) {
			rec = []string{a, num("pages"), num("links"), num("dofl"), date("first")}
		}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
