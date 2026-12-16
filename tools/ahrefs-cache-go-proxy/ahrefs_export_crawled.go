package main

// Free "this page" export for Crawled pages (seCrawledPagesList, GET; object rows, not a shape table).

import (
	"encoding/json"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

var cpHeader = []string{"Page URL", "Page title", "Page HTTP code", "UR", "First seen", "Last crawled", "Last attempt",
	"Publish date", "Language", "Page type", "Category"}

func cpEpoch(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "", true
	case float64:
		return time.Unix(int64(x), 0).UTC().Format("2006-01-02 15:04:05"), true
	}
	return "", false
}

// cpLeaves turns an ML score JSON ({"/A":9,"/A/B":8,"/C":5}) into the CSV text: the deepest path of each
// branch, branches ordered by their top-level score (highest first, ties keep path order), "; " joined.
func cpLeaves(raw any) (string, bool) {
	if raw == nil {
		return "", true
	}
	s, isStr := raw.(string)
	if !isStr {
		return "", false
	}
	if s == "" {
		return "", true
	}
	var sc map[string]float64
	if json.Unmarshal([]byte(s), &sc) != nil {
		return "", false
	}
	paths := make([]string, 0, len(sc))
	for p := range sc {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	var leaves []string
	for _, p := range paths {
		isLeaf := true
		for _, q := range paths {
			if strings.HasPrefix(q, p+"/") {
				isLeaf = false
				break
			}
		}
		if isLeaf {
			leaves = append(leaves, p)
		}
	}
	top := func(p string) float64 { return sc["/"+strings.SplitN(p, "/", 3)[1]] }
	sort.SliceStable(leaves, func(i, j int) bool { return top(leaves[i]) > top(leaves[j]) })
	var out []string
	for _, l := range leaves {
		n, good := blPath(l)
		if !good {
			return "", false
		}
		out = append(out, n)
	}
	return strings.Join(out, "; "), true
}

func cpCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	var top []json.RawMessage
	var d struct {
		Pages []map[string]any `json:"pages"`
	}
	if json.Unmarshal(body, &top) != nil || len(top) != 2 || json.Unmarshal(top[1], &d) != nil || len(d.Pages) == 0 {
		return nil, false
	}
	recs := [][]string{cpHeader}
	for _, p := range d.Pages {
		ok := true
		ep := func(k string) string { s, f := cpEpoch(p[k]); ok = ok && f; return s }
		u, title := okStr(p["url"]), okStr(p["title"])
		for _, t := range []string{u, title} {
			if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
				return nil, false
			}
		}
		code := ""
		if f, isNum := p["httpCode"].(float64); isNum {
			code = strconv.FormatFloat(f, 'f', -1, 64)
		} else if p["httpCode"] != nil {
			return nil, false
		}
		ur := ""
		if f, isNum := p["ur"].(float64); isNum {
			if f < 5 { // low UR keeps its decimal in the official CSV; 5 and above is rounded
				ur = strconv.FormatFloat(f, 'f', -1, 64)
			} else {
				ur = strconv.FormatFloat(math.Round(f), 'f', -1, 64)
			}
		} else if p["ur"] != nil {
			return nil, false
		}
		var langs []string
		if l, isList := p["languages"].([]any); isList {
			for _, x := range l {
				langs = append(langs, okStr(x))
			}
		} else if p["languages"] != nil {
			return nil, false
		}
		ptype, g1 := cpLeaves(p["mlTypesJson"])
		cat, g2 := cpLeaves(p["mlCategoriesJson"])
		rec := []string{u, title, code, ur, ep("firstSeen"), ep("downloadStamp"), ep("lastAttempt"), ep("publishDate"),
			strings.Join(langs, ", "), ptype, cat}
		if !ok || !g1 || !g2 {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
