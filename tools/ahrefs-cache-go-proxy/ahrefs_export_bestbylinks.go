package main

// Free "this page" export for Best by links (seGetTopPagesByLinks, POST), External backlinks tab only.

import (
	"encoding/json"
	"net/url"
	"strings"
)

var blkHeader = []string{"Page title", "Page URL", "Language", "Platform", "UR", "Referring domains", "Top DR",
	"Links to target", "New Links", "Lost Links", "Dofollow", "Nofollow", "Redirects", "Page HTTP code",
	"First seen", "Last seen"}

var blkFields = [][2]string{
	{"title", "Direct|Backlink|target|page_info|title"}, {"url", "Direct|Backlink|target|url|URL"},
	{"lang", "Direct|Backlink|target|page_info|languages"}, {"platform", "Direct|Backlink|target|page_info|powered by"},
	{"ur", "Direct|Backlink|target|page_info|ur"}, {"http", "Direct|Backlink|target|page_info|HTTP code"},
	{"refd", "Uniq|Backlink|source|domain name|root domain hash"}, {"dr", "Max|Backlink|source|domain|DR"},
	{"links", "Uniq|Backlink|source|link|id"}, {"newl", "CountIf|Backlink|source|link|link crawl|is new"},
	{"lostl", "CountIf|Backlink|source|link|link crawl|is lost"}, {"dofl", "CountIf|Backlink|source|link|link info|is dofollow"},
	{"nofl", "CountIf|Backlink|source|link|link info|is nofollow"}, {"redir", "CountIf|Backlink|source|page|crawl|is redirect"},
	{"first", "Direct|Backlink|source|group|crawl|first seen"}, {"last", "Max|Backlink|source|link|link crawl|last visited"},
}

func blkCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("_body") == "" { // GET: Most linked pages
		return mlCSV(mode, body, q)
	}
	if q.Get("hidden") != "" {
		return nil, false
	}
	var rq struct {
		Links string `json:"links"`
	}
	if json.Unmarshal([]byte(q.Get("_body")), &rq) != nil || rq.Links != "external-links" {
		return nil, false // only the External backlinks tab is verified
	}
	ix, n, good := rdIndexFor([]byte(q.Get("_body")), blkFields)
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
	recs := [][]string{blkHeader}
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
				langs = append(langs, okStr(x)) // this export keeps raw codes
			}
		}
		if l, _ := g("platform").([]any); len(l) > 0 {
			for _, x := range l {
				plats = append(plats, okStr(x))
			}
		}
		title, u := okStr(g("title")), okStr(g("url"))
		for _, t := range []string{title, u} {
			if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
				return nil, false
			}
		}
		rec := []string{title, u, strings.Join(langs, ", "), strings.Join(plats, ", "), num("ur"), num("refd"), num("dr"),
			num("links"), num("newl"), num("lostl"), num("dofl"), num("nofl"), num("redir"), okStr(g("http")),
			date("first"), date("last")}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
