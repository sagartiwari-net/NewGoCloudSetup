package main

// Free "this page" export for Paid keywords (seGetPaidKeywordsV2, GET). The previous-organic columns come
// from shape fields the proxy appends to the page request (see ahrefs_links_rewrite.go). Monthly only.

import (
	"encoding/json"
	"net/url"
	"strings"
)

var pkHeader = []string{"Keyword", "Previous ad title", "Current ad title", "Previous ad display URL", "Current ad display URL",
	"Previous ad description", "Current ad description", "Volume", "KD", "CPC", "Previous paid traffic", "Current paid traffic",
	"Paid traffic change", "Previous ad block", "Previous ad position", "Current ad block", "Current ad position", "Previous URL",
	"Current URL", "Previous organic traffic", "Current organic traffic", "Organic traffic change", "Current organic position",
	"Current organic URL inside", "Previous organic position", "Previous organic URL inside", "SERP features", "Previous date",
	"Current date"}

const pkK = "Direct|KeywordsCompared|"

var pkFields = [][2]string{
	{"kw", pkK + "MergedKeyword|text"},
	{"pTitle", pkK + "PreviousKeyword|best_position_title"}, {"cTitle", pkK + "CurrentKeyword|best_position_title"},
	{"pVis", pkK + "PreviousKeyword|best_position_url_visual"}, {"cVis", pkK + "CurrentKeyword|best_position_url_visual"},
	{"pDesc", pkK + "PreviousKeyword|best_position_description"}, {"cDesc", pkK + "CurrentKeyword|best_position_description"},
	{"vol", pkK + "MergedKeyword|volume"}, {"kd", pkK + "MergedKeyword|difficulty"}, {"cpc", pkK + "MergedKeyword|cpc"},
	{"pTraf", pkK + "PreviousKeyword|traffic"}, {"cTraf", pkK + "CurrentKeyword|traffic"}, {"dTraf", pkK + "Diff|traffic_diff"},
	{"pKind", pkK + "PreviousKeyword|best_position_kind"}, {"cKind", pkK + "CurrentKeyword|best_position_kind"},
	{"pPos", pkK + "PreviousKeyword|best_location_position"}, {"cPos", pkK + "CurrentKeyword|best_location_position"},
	{"pURL", pkK + "PreviousKeyword|best_position_url"}, {"cURL", pkK + "CurrentKeyword|best_position_url"},
	{"pOrgTraf", pkK + "PreviousKeyword|traffic_alt_new_ml"}, {"cOrgTraf", pkK + "CurrentKeyword|traffic_alt_new_ml"},
	{"cOrgPos", pkK + "CurrentKeyword|best_position_alt_new"}, {"cOrgKind", pkK + "CurrentKeyword|best_position_kind_alt_new"},
	{"pOrgPos", pkK + "PreviousKeyword|best_position_alt_new"}, {"pOrgKind", pkK + "PreviousKeyword|best_position_kind_alt_new"},
	{"serp", pkK + "MergedKeyword|serp_features"},
	{"pDate", pkK + "PreviousKeyword|last_update"}, {"cDate", pkK + "CurrentKeyword|last_update"},
}

func pkCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	avg := q.Get("vol") == "average"
	if q.Get("hidden") != "" || (q.Get("vol") != "monthly" && !avg) {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	src.RawQuery = tmRewriteFor(src.Path, src.RawQuery)
	fields := pkFields
	if avg { // average volume reads the *_avg variants of volume and traffic
		fields = append([][2]string{}, pkFields...)
		sub := map[string]string{"vol": pkK + "MergedKeyword|volume_avg", "pTraf": pkK + "PreviousKeyword|traffic_avg",
			"cTraf": pkK + "CurrentKeyword|traffic_avg", "pOrgTraf": pkK + "PreviousKeyword|traffic_alt_avg_new_ml",
			"cOrgTraf": pkK + "CurrentKeyword|traffic_alt_avg_new_ml"}
		for i, f := range fields {
			if v, ok := sub[f[0]]; ok {
				fields[i] = [2]string{f[0], v}
			}
		}
	}
	ix, n, good := rdIndexFor([]byte(src.Query().Get("input")), fields)
	if !good {
		return nil, false
	}
	var top []json.RawMessage
	var d struct {
		Rows [][]any `json:"rows"`
	}
	if json.Unmarshal(body, &top) != nil || len(top) != 2 || json.Unmarshal(top[1], &d) != nil {
		return nil, false
	}
	if d.Rows == nil { // rows may sit under rows.rows
		var d2 struct {
			Rows struct {
				Rows [][]any `json:"rows"`
			} `json:"rows"`
		}
		if json.Unmarshal(top[1], &d2) != nil {
			return nil, false
		}
		d.Rows = d2.Rows.Rows
	}
	if len(d.Rows) == 0 {
		return nil, false
	}
	recs := [][]string{pkHeader}
	for _, r := range d.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		s := func(k string) string { return okStr(g(k)) }
		num := func(k string) string { v, f := blNum(g(k)); ok = ok && f; return v }
		date := func(k string) string { v, f := okDate(s(k)); ok = ok && f; return v }
		block := func(k string) string {
			if s(k) == "" {
				return ""
			}
			nm, found := okSerpName[s(k)]
			if !found || (s(k) != "paid_top" && s(k) != "paid_bottom") {
				ok = false
			}
			return nm
		}
		// Average volume: the paid traffic change is computed by Ahrefs from unrounded values (the rounded
		// difference is off by one on about 1 row in 3), so rows with both sides are refused there.
		dTraf := func(p, c, d string) string {
			if avg && p != "" && c != "" {
				ok = false
			}
			return d
		}
		cpc, f := tpMoney(g("cpc"))
		ok = ok && f
		for _, k := range []string{"cOrgKind", "pOrgKind"} {
			if v := s(k); v != "" && v != "organic" && v != "ai_overview" && v != "image" && v != "news" {
				return nil, false // other organic position kinds: unverified
			}
		}
		// "Organic traffic change" is computed by Ahrefs from unrounded values that the API does not expose:
		// the difference of the two rounded numbers is off by one on about half of the rows that have both
		// sides, so those rows are refused. A row with only one side prints no change.
		change := ""
		if s("pOrgTraf") != "" && s("cOrgTraf") != "" {
			return nil, false
		}
		var feats []string
		if l, _ := g("serp").([]any); len(l) > 0 {
			for _, x := range l {
				nm, found := okSerpName[okStr(x)]
				if !found {
					return nil, false
				}
				feats = append(feats, nm)
			}
		}
		rec := []string{s("kw"), s("pTitle"), s("cTitle"), s("pVis"), s("cVis"), s("pDesc"), s("cDesc"), num("vol"), num("kd"), cpc,
			num("pTraf"), num("cTraf"), dTraf(num("pTraf"), num("cTraf"), num("dTraf")), block("pKind"), num("pPos"), block("cKind"), num("cPos"), s("pURL"), s("cURL"),
			num("pOrgTraf"), num("cOrgTraf"), change, num("cOrgPos"), okKind(s("cOrgKind")), num("pOrgPos"), okKind(s("pOrgKind")),
			strings.Join(feats, ", "), date("pDate"), date("cDate")}
		if !ok {
			return nil, false
		}
		for _, i := range []int{0, 1, 2, 3, 4, 5, 6, 17, 18} {
			if rec[i] == "" {
				continue
			}
			switch rec[i][0] {
			case '=', '+', '-', '@':
				rec[i] = "'" + rec[i]
			case '\t', '\r':
				return nil, false
			}
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
