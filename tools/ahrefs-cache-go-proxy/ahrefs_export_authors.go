package main

// Free "this page" export for Linking authors (seAuthors, POST).

import (
	"encoding/json"
	"net/url"
	"strings"
)

var auHeader = []string{"Author name", "Ref. domains", "Top DR", "Ref. pages", "Pages total traffic", "Links to target",
	"New links", "Lost links", "First linked", "Last linked", "Lost"}

var auFields = [][2]string{
	{"name", "Any|Backlink|source|page|page|author"}, {"links", "Count|Backlink|source|link|id"},
	{"refd", "Uniq|Backlink|source|domain name|root domain hash"}, {"lostAt", "Direct|Backlink|source|group|crawl|last seen"},
	{"dr", "Max|Backlink|source|domain|DR"}, {"pages", "Uniq|Backlink|source|page|url|URL"},
	{"traffic", "Direct|Backlink|source|group|metrics|traffic"}, {"newl", "CountIf|Backlink|source|link|link crawl|is new"},
	{"lostl", "CountIf|Backlink|source|link|link crawl|is lost"}, {"first", "Min|Backlink|source|link|link crawl|first seen"},
	{"last", "Max|Backlink|source|link|link crawl|last discovered"},
}

func auCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	ix, n, good := rdIndexFor([]byte(q.Get("_body")), auFields)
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
	recs := [][]string{auHeader}
	for _, r := range d.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
		date := func(k string) string { s, f := okDate(okStr(g(k))); ok = ok && f; return s }
		lostDate := ""
		if r[ix["lostAt"]] != nil {
			lostDate = date("lostAt")
		}
		name := okStr(g("name"))
		if name != "" && strings.ContainsRune("=+-@\t\r", rune(name[0])) {
			return nil, false
		}
		rec := []string{name, num("refd"), num("dr"), num("pages"), num("traffic"), num("links"), num("newl"), num("lostl"),
			date("first"), date("last"), lostDate}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
