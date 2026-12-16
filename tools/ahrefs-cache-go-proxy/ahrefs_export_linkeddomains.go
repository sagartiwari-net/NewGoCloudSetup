package main

// Free "this page" export for Linked domains (seLinkedDomains, GET).

import (
	"encoding/json"
	"net/url"
	"strings"
)

var ldHeader = []string{"Domain", "DR", "Dofollow ref. domains", "Dofollow linked domains", "Traffic", "Linked pages",
	"Links from target", "Dofollow", "First seen"}

var ldFields = [][2]string{
	{"domain", "Any|Backlink|target|domain name|root name"}, {"links", "Count|Backlink|source|link|id"},
	{"pages", "Uniq|Backlink|target|url|URL"}, {"dr", "Any|Backlink|target|domain|DR"},
	{"refd", "Any|Backlink|target|domain|ref domains"}, {"linkd", "Any|Backlink|target|domain|linked domains"},
	{"traffic", "Any|Backlink|target|domain|search|traffic"}, {"dofl", "CountIf|Backlink|source|link|link info|is dofollow"},
	{"first", "Direct|Backlink|source|group|crawl|first seen"},
}

func ldCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	input := src.Query().Get("input")
	ix, n, good := rdIndexFor([]byte(input), ldFields)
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
	recs := [][]string{ldHeader}
	for _, r := range d.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
		date := func(k string) string { s, f := okDate(okStr(g(k))); ok = ok && f; return s }
		dom := okStr(g("domain"))
		if dom == "" || strings.ContainsRune("=+-@\t\r", rune(dom[0])) {
			return nil, false
		}
		rec := []string{dom, num("dr"), num("refd"), num("linkd"), num("traffic"), num("pages"), num("links"),
			num("dofl"), date("first")}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
