package main

// Free "this page" export for the Anchors report (seAnchors, POST). Shape-driven like refdomains.

import (
	"encoding/json"
	"net/url"
	"strings"
)

var anHeader = []string{"Anchor text", "Ref. domains", "Top DR", "Ref. pages", "Links to target", "New links",
	"Lost links", "Dofollow links", "First seen", "Lost"}

const anP = "Backlink|source|"

var anFields = [][2]string{
	{"anchor", "Any|" + anP + "link|link info|anchor"},
	{"links", "Count|" + anP + "link|id"},
	{"refd", "Uniq|" + anP + "domain name|root domain hash"},
	{"first", "Direct|" + anP + "group|crawl|first seen"},
	{"lost", "Direct|" + anP + "group|crawl|last seen"},
	{"dr", "Max|" + anP + "domain|DR"},
	{"pages", "Uniq|" + anP + "page|url|URL"},
	{"newl", "CountIf|" + anP + "link|link crawl|is new"},
	{"lostl", "CountIf|" + anP + "link|link crawl|is lost"},
	{"dofl", "CountIf|" + anP + "link|link info|is dofollow"},
}

func anCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	ix, n, good := rdIndexFor([]byte(q.Get("_body")), anFields)
	if !good {
		return nil, false
	}
	var top []json.RawMessage
	if json.Unmarshal(body, &top) != nil || len(top) != 2 {
		return nil, false
	}
	var d struct {
		Rows [][]any `json:"rows"`
	}
	if json.Unmarshal(top[1], &d) != nil {
		return nil, false
	}
	recs := [][]string{anHeader}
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
			a = "'" + a // same spreadsheet-formula escaping as the official CSV
		}
		rec := []string{a, num("refd"), num("dr"), num("pages"), num("links"), num("newl"), num("lostl"), num("dofl"),
			date("first"), date("lost")}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
