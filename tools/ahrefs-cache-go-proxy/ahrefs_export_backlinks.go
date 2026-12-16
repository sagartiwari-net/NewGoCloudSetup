package main

// Free "this page" export for the Backlinks report (seBacklinks). Same rule as the other
// converters: anything not yet verified against an official CSV makes the conversion fail.

import (
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

var blHeader = []string{"Referring page title", "Referring page URL", "Language", "Platform", "Referring page HTTP code",
	"Domain rating", "UR", "Domain traffic", "Referring domains", "Linked domains", "External links", "Page traffic",
	"Keywords", "Target URL", "Left context", "Anchor", "Right context", "Redirect Chain URLs",
	"Redirect Chain status codes", "Type", "Is spam", "Content", "Nofollow", "UGC", "Sponsored", "Rendered", "Raw",
	"Lost status", "Drop reason", "Discovered status", "First seen", "Last seen", "Lost", "Author", "Page type",
	"Page category", "Links in group"}

// blPath renders a page type / category path as its labels joined by " > ", one label per path prefix
// (e.g. /Internet_and_Telecom/Web_Services -> "Internet > Web services"). An unknown prefix refuses.
func blPath(path string) (string, bool) {
	var out []string
	cur := ""
	for _, x := range strings.Split(path, "/") {
		if x == "" {
			continue
		}
		cur += "/" + x
		n, found := blLabels[cur]
		if !found {
			return "", false
		}
		out = append(out, n)
	}
	return strings.Join(out, " > "), len(out) > 0
}

// blCategories: the API lists leaf paths (a path itself may contain a comma); the CSV orders them
// by the score of their top-level category (r33 JSON), highest first, ties in API order.
func blCategories(list, scores string) (string, bool) {
	var leaves []string
	for _, p := range strings.Split(list, ",") {
		if strings.HasPrefix(p, "/") || len(leaves) == 0 {
			leaves = append(leaves, p)
		} else {
			leaves[len(leaves)-1] += "," + p
		}
	}
	var sc map[string]float64
	if json.Unmarshal([]byte(scores), &sc) != nil {
		return "", false
	}
	score := func(leaf string) (float64, bool) {
		parts := strings.SplitN(leaf, "/", 3)
		if len(parts) < 2 {
			return 0, false
		}
		v, found := sc["/"+parts[1]]
		return v, found
	}
	for _, l := range leaves {
		if _, found := score(l); !found {
			return "", false
		}
	}
	sort.SliceStable(leaves, func(i, j int) bool { a, _ := score(leaves[i]); b, _ := score(leaves[j]); return a > b })
	var names []string
	for _, l := range leaves {
		n, good := blPath(l)
		if !good {
			return "", false
		}
		names = append(names, n)
	}
	return strings.Join(names, "; "), true
}

func blNum(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case string:
		return x, true
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true
	}
	return "", false
}

func blEmptyList(v any) bool {
	l, ok := v.([]any)
	return v == nil || (ok && len(l) == 0)
}

// blCols maps a CSV value to the shape field that feeds it; blIndex resolves them per request because the
// page's shape differs by grouping (one-per-domain adds a Count column, all-links does not).
const blP = "Backlink|source|"

var blFields = map[string]string{
	"title": blP + "page|page|title", "url": blP + "page|url|URL", "lang": blP + "page|page|languages",
	"platform": blP + "page|page|powered by", "type": blP + "link|link info|type", "http": blP + "page|crawl|HTTP code",
	"first": blP + "link|link crawl|first seen", "lostReason": blP + "link|lost deindexed|lost reason",
	"drop": blP + "page|deindexed|drop reason", "disc": blP + "link|link crawl|discovered status",
	"author": blP + "page|page|author", "dofollow": blP + "link|link info|is dofollow",
	"nofollow": blP + "link|link info|is nofollow", "ugc": blP + "link|link info|is UGC",
	"sponsored": blP + "link|link info|is sponsored", "content": blP + "link|link info|is content",
	"dr": blP + "domain|DR", "dtraffic": blP + "domain|search|traffic", "spam": blP + "domain name|is spam",
	"ptraffic": blP + "page|search|traffic", "pkeys": blP + "page|search|positions",
	"linked": blP + "page|links|linked domains", "ext": blP + "page|page|external links",
	"ptype": blP + "page|page|page_types_api", "pcat": blP + "page|page|page_categories_api",
	"mlcat": blP + "page|page|ml_categories_json", "ur": blP + "page|links|ur",
	"visited": blP + "link|link crawl|last visited", "refd": blP + "page|links|ref domains",
	"left": blP + "link|link info|left snippet", "anchor": blP + "link|link info|anchor",
	"right": blP + "link|link info|right snippet", "target": "Backlink|target|url|URL",
	"js": blP + "link|link crawl|JS crawl", "raw": blP + "link|link crawl|HTTP crawl",
	"rkind": blP + "link|redirect chain|kind", "rurl": blP + "link|redirect chain|URL",
	"bsrc":    blP + "link|lost deindexed|broken redirect source",
	"bnew":    blP + "link|lost deindexed|broken redirect new target",
	"breason": blP + "link|lost deindexed|broken redirect reason", "lastseen": blP + "link|link crawl|last seen",
}

// blIndex returns name -> row index for the request's shape ("count" for the Count aggregate), and
// false if a field we need is missing or the shape has an aggregate we do not know.
func blIndex(input string) (map[string]int, bool) { return blIndexWith(input, blFields) }

func blIndexWith(input string, fields map[string]string) (map[string]int, bool) {
	var in struct {
		Params struct {
			Shape []struct {
				FieldName []json.RawMessage `json:"field_name"`
			} `json:"shape"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(input), &in) != nil {
		return nil, false
	}
	byPath := map[string]int{}
	ix := map[string]int{}
	for i, sh := range in.Params.Shape {
		if len(sh.FieldName) != 2 {
			return nil, false
		}
		var kind string
		json.Unmarshal(sh.FieldName[0], &kind)
		switch kind {
		case "Direct":
			var d struct {
				Field []string `json:"field"`
			}
			if json.Unmarshal(sh.FieldName[1], &d) != nil {
				return nil, false
			}
			byPath[strings.Join(d.Field, "|")] = i
		case "Agg":
			var a []json.RawMessage
			if json.Unmarshal(sh.FieldName[1], &a) != nil || len(a) == 0 || string(a[0]) != `["Count"]` {
				return nil, false
			}
			ix["count"] = i
		default:
			return nil, false
		}
	}
	for k, path := range fields {
		i, found := byPath[path]
		if !found {
			return nil, false
		}
		ix[k] = i
	}
	return ix, true
}

func blRecord(r []any, ix map[string]int, nShape int) ([]string, bool) {
	if len(r) != nShape {
		return nil, false
	}
	_, grouped := ix["count"]
	out := make([]string, len(blHeader))
	ok := true
	g := func(k string) any { return r[ix[k]] }
	num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
	boolf := func(k string) string { s, f := okBool(g(k)); ok = ok && f; return s }
	date := func(k string) string { s, f := okDate(okStr(g(k))); ok = ok && f; return s }
	out[0], out[1] = okStr(g("title")), okStr(g("url"))
	if l, _ := g("lang").([]any); len(l) == 1 {
		out[2] = okStr(l[0])
	} else if len(l) > 1 {
		var ls []string // several languages: joined ", " in API order (verified on Organic keywords)
		for _, x := range l {
			ls = append(ls, okStr(x))
		}
		out[2] = strings.Join(ls, ", ")
	}
	if l, _ := g("platform").([]any); len(l) > 0 {
		var ps []string
		for _, x := range l {
			ps = append(ps, okStr(x))
		}
		out[3] = strings.Join(ps, ", ")
	}
	out[4] = okStr(g("http"))
	out[5], out[6], out[7], out[8] = num("dr"), num("ur"), num("dtraffic"), num("refd")
	out[9], out[10], out[11], out[12] = num("linked"), num("ext"), num("ptraffic"), num("pkeys")
	out[13], out[14], out[15], out[16] = okStr(g("target")), okStr(g("left")), okStr(g("anchor")), okStr(g("right"))
	if !blEmptyList(g("rkind")) || !blEmptyList(g("rurl")) {
		k, _ := g("rkind").([]any)
		u, _ := g("rurl").([]any)
		if len(k) != len(u) || len(k) == 0 {
			return nil, false
		}
		var us, ks []string // multi-hop chains are joined ", " (verified on Broken backlinks)
		for i := range k {
			us, ks = append(us, okStr(u[i])), append(ks, okStr(k[i]))
		}
		out[17], out[18] = strings.Join(us, ", "), strings.Join(ks, ", ")
	}
	out[19] = okStr(g("type"))
	out[20], out[21], out[22], out[23], out[24] = boolf("spam"), boolf("content"), boolf("nofollow"), boolf("ugc"), boolf("sponsored")
	out[25], out[26] = boolf("js"), boolf("raw")
	if g("drop") != nil || g("bsrc") != nil || g("bnew") != nil || g("breason") != nil {
		return nil, false // drop reason / broken redirect columns: not verified
	}
	out[27], out[32] = okStr(g("lostReason")), date("lastseen")
	out[29] = okStr(g("disc"))
	out[30], out[31] = date("first"), date("visited")
	out[33] = okStr(g("author"))
	if t := okStr(g("ptype")); t != "" {
		n, good := blPath(t)
		if !good {
			return nil, false
		}
		out[34] = n
	}
	if c := okStr(g("pcat")); c != "" {
		n, good := blCategories(c, okStr(g("mlcat")))
		if !good {
			return nil, false
		}
		out[35] = n
	}
	if grouped {
		out[36] = num("count")
	}
	// Official CSVs neutralise spreadsheet formulas: a text cell starting with = + - @ gets a leading
	// apostrophe (seen on "Right context"). Applied to every free-text column; tab/CR starts are unverified.
	for _, i := range []int{0, 1, 3, 13, 14, 15, 16, 17, 19, 33} {
		if out[i] == "" {
			continue
		}
		switch out[i][0] {
		case '=', '+', '-', '@':
			out[i] = "'" + out[i]
		case '\t', '\r':
			return nil, false
		}
	}
	if !grouped {
		out = out[:36] // all-links view: no "Links in group" column
	}
	return out, ok
}

func blCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	var top []json.RawMessage
	if json.Unmarshal(body, &top) != nil || len(top) != 2 {
		return nil, false
	}
	var d struct {
		Data struct {
			Rows [][]any `json:"rows"`
		} `json:"data"`
	}
	if json.Unmarshal(top[1], &d) != nil {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	ix, good := blIndex(src.Query().Get("input"))
	if !good {
		return nil, false
	}
	nShape := blShapeLen(src.Query().Get("input"))
	hdr := blHeader
	if _, grouped := ix["count"]; !grouped {
		hdr = blHeader[:36]
	}
	recs := [][]string{hdr}
	for _, r := range d.Data.Rows {
		rec, good := blRecord(r, ix, nShape)
		if !good {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}

func blShapeLen(input string) int {
	var in struct {
		Params struct {
			Shape []json.RawMessage `json:"shape"`
		} `json:"params"`
	}
	json.Unmarshal([]byte(input), &in)
	return len(in.Params.Shape)
}
