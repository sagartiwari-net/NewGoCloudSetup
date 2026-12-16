package main

// Free "this page" export for the Referring domains report (seRefdomains, POST). Shape-driven like
// backlinks: columns are located by the field paths in the page request, anything unexpected refuses.

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
)

var rdHeader = []string{"Domain", "Is spam", "DR", "Dofollow ref. domains", "Dofollow linked domains", "Traffic ",
	"Keywords ", "Links to target", "New links", "Lost links", "Dofollow links", "First seen", "Lost"}

const rdP = "Backlink|source|"

// csv column -> "<agg>|<field path>" ("Direct" for plain fields).
var rdFields = [][2]string{
	{"domain", "Any|" + rdP + "domain name|root name"},
	{"spam", "Direct|" + rdP + "domain name|is spam grouped"},
	{"dr", "Any|" + rdP + "domain|DR"},
	{"drefd", "Any|" + rdP + "domain|ref domains"},
	{"dlinked", "Any|" + rdP + "domain|linked domains"},
	{"traffic", "Any|" + rdP + "domain|search|traffic"},
	{"keywords", "Any|" + rdP + "domain|search|positions"},
	{"links", "Count|" + rdP + "link|id"},
	{"newl", "CountIf|" + rdP + "link|link crawl|is new"},
	{"lostl", "CountIf|" + rdP + "link|link crawl|is lost"},
	{"dofl", "CountIf|" + rdP + "link|link info|is dofollow"},
	{"first", "Direct|" + rdP + "group|crawl|first seen"},
	{"lost", "Direct|" + rdP + "group|crawl|last seen"},
}

func rdIndex(body []byte) (map[string]int, int, bool) { return rdIndexFor(body, rdFields) }

func rdIndexFor(body []byte, fields [][2]string) (map[string]int, int, bool) {
	var in struct {
		Params struct {
			Shape []struct {
				FieldName []json.RawMessage `json:"field_name"`
			} `json:"shape"`
		} `json:"params"`
	}
	if json.Unmarshal(body, &in) != nil {
		return nil, 0, false
	}
	byKey := map[string]int{}
	for i, sh := range in.Params.Shape {
		if len(sh.FieldName) != 2 {
			return nil, 0, false
		}
		var kind string
		json.Unmarshal(sh.FieldName[0], &kind)
		switch kind {
		case "Direct":
			var d struct {
				Field []string `json:"field"`
			}
			if json.Unmarshal(sh.FieldName[1], &d) != nil {
				return nil, 0, false
			}
			byKey["Direct|"+strings.Join(d.Field, "|")] = i
		case "Agg":
			var a []json.RawMessage
			if json.Unmarshal(sh.FieldName[1], &a) != nil || len(a) != 2 {
				return nil, 0, false
			}
			var fn []string
			var f struct {
				Field []string `json:"field"`
			}
			if json.Unmarshal(a[0], &fn) != nil || len(fn) != 1 || json.Unmarshal(a[1], &f) != nil {
				return nil, 0, false
			}
			byKey[fn[0]+"|"+strings.Join(f.Field, "|")] = i
		default:
			return nil, 0, false
		}
	}
	ix := map[string]int{}
	for _, f := range fields {
		i, found := byKey[f[1]]
		if !found {
			return nil, 0, false
		}
		ix[f[0]] = i
	}
	return ix, len(in.Params.Shape), true
}

func rdRecord(r []any, ix map[string]int, n int) ([]string, bool) {
	if len(r) != n {
		return nil, false
	}
	ok := true
	g := func(k string) any { return r[ix[k]] }
	num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
	date := func(k string) string { s, f := okDate(okStr(g(k))); ok = ok && f; return s }
	spam, f := okBool(g("spam"))
	ok = ok && f
	out := []string{okStr(g("domain")), spam, num("dr"), num("drefd"), num("dlinked"), num("traffic"),
		num("keywords"), num("links"), num("newl"), num("lostl"), num("dofl"), date("first"), date("lost")}
	if out[0] != "" && strings.ContainsRune("=+-@\t\r", rune(out[0][0])) {
		return nil, false // formula-looking domain: escaping not verified here
	}
	return out, ok
}

// rdCSV converts a cached seRefdomains response; the page's POST body is in q["_body"].
func rdCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	ix, n, good := rdIndex([]byte(q.Get("_body")))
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
	recs := [][]string{rdHeader}
	for _, r := range d.Rows {
		rec, good := rdRecord(r, ix, n)
		if !good {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}

var _ = http.MethodPost
