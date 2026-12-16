package main

// Free "this page" export for Referring IPs (seRefIPs, POST), subnet grouping only.

import (
	"encoding/json"
	"net/url"
	"strings"
)

var ripHeader = []string{"Subnet", "Ref. domains", "Top DR", "Links to target", "New links", "Lost links", "Dofollow links",
	"First seen", "Lost", "IPs in subnet", "Country", "ISP"}

var ripFields = [][2]string{
	{"subnet", "Any|Backlink|source|page|page|ip address class c"}, {"links", "Count|Backlink|source|link|id"},
	{"refd", "Uniq|Backlink|source|domain name|root domain hash"}, {"dofl", "CountIf|Backlink|source|link|link info|is dofollow"},
	{"ips", "Uniq|Backlink|source|page|page|ip address"}, {"country", "Any|Backlink|source|page|page|ip address class c country"},
	{"isp", "Any|Backlink|source|page|page|ip address class c isp"}, {"first", "Direct|Backlink|source|group|crawl|first seen"},
	{"lostAt", "Direct|Backlink|source|group|crawl|last seen"}, {"dr", "Max|Backlink|source|domain|DR"},
	{"newl", "CountIf|Backlink|source|link|link crawl|is new"}, {"lostl", "CountIf|Backlink|source|link|link crawl|is lost"},
}

func ripCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	var rq struct {
		GroupMode string `json:"group_mode"`
	}
	if json.Unmarshal([]byte(q.Get("_body")), &rq) != nil || rq.GroupMode != "BySubnet" {
		return nil, false // only subnet grouping is verified
	}
	ix, n, good := rdIndexFor([]byte(q.Get("_body")), ripFields)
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
	recs := [][]string{ripHeader}
	for _, r := range d.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
		date := func(k string) string { s, f := okDate(okStr(g(k))); ok = ok && f; return s }
		lostDate := ""
		if g("lostAt") != nil {
			lostDate = date("lostAt")
		}
		sub, cc, isp := okStr(g("subnet")), okStr(g("country")), okStr(g("isp"))
		for _, t := range []string{sub, isp} {
			if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
				return nil, false
			}
		}
		rec := []string{sub, num("refd"), num("dr"), num("links"), num("newl"), num("lostl"), num("dofl"),
			date("first"), lostDate, num("ips"), strings.ToUpper(cc), isp}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
