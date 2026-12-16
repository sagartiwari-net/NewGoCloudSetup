package main

// Free "this page" export for Most linked pages (seGetTopPagesByLinks, GET, links=internal-links). The same
// API call serves Best by links (POST, external-links, see blkCSV); blkCSV hands GET requests to this.

import (
	"encoding/json"
	"math"
	"net/url"
	"strconv"
	"strings"
)

var mlHeader = []string{"Page title", "Page URL", "Language", "Platform", "UR", "Links to target", "Dofollow", "Nofollow",
	"Redirects", "Canonical", "Page HTTP code", "First seen", "Last seen"}

var mlFields = [][2]string{
	{"title", "Direct|Backlink|target|page_info|title"}, {"url", "Direct|Backlink|target|url|URL"},
	{"lang", "Direct|Backlink|target|page_info|languages"}, {"platform", "Direct|Backlink|target|page_info|powered by"},
	{"ur", "Direct|Backlink|target|page_info|ur"}, {"http", "Direct|Backlink|target|page_info|HTTP code"},
	{"links", "Uniq|Backlink|source|link|id"}, {"dofl", "CountIf|Backlink|source|link|link info|is dofollow"},
	{"nofl", "CountIf|Backlink|source|link|link info|is nofollow"}, {"redir", "CountIf|Backlink|source|page|crawl|is redirect"},
	{"canon", "CountIf|Backlink|source|link|link info|is canonical"}, {"first", "Direct|Backlink|source|group|crawl|first seen"},
	{"last", "Max|Backlink|source|link|link crawl|last visited"},
}

func mlCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	input := src.Query().Get("input")
	var rq struct {
		Links string `json:"links"`
	}
	if json.Unmarshal([]byte(input), &rq) != nil || rq.Links != "internal-links" {
		return nil, false
	}
	ix, n, good := rdIndexFor([]byte(input), mlFields)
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
	recs := [][]string{mlHeader}
	for _, r := range d.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
		date := func(k string) string { s, f := okDate(okStr(g(k))); ok = ok && f; return s }
		var langs, plats []string
		if l, _ := g("lang").([]any); len(l) > 0 {
			for _, x := range l {
				langs = append(langs, okStr(x))
			}
		}
		if l, _ := g("platform").([]any); len(l) > 0 {
			for _, x := range l {
				plats = append(plats, okStr(x))
			}
		}
		ur := ""
		if f, isNum := g("ur").(float64); isNum {
			if f < 5 { // same rule as Crawled pages: low UR keeps its decimal
				ur = strconv.FormatFloat(f, 'f', -1, 64)
			} else {
				ur = strconv.FormatFloat(math.Round(f), 'f', -1, 64)
			}
		} else if g("ur") != nil {
			return nil, false
		}
		title, u := okStr(g("title")), okStr(g("url"))
		for _, t := range []string{title, u} {
			if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
				return nil, false
			}
		}
		rec := []string{title, u, strings.Join(langs, ", "), strings.Join(plats, ", "), ur, num("links"), num("dofl"),
			num("nofl"), num("redir"), num("canon"), okStr(g("http")), date("first"), date("last")}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
