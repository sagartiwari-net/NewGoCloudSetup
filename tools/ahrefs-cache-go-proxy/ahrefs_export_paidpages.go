package main

// Free "this page" export for Paid pages (seGetTopLandingPages, GET, monthly, all countries). Previous
// keyword / ad counts come from the two extra fields added by tmLandingRewriteInput; the changes are
// current minus previous (whole numbers, so exact; blank when unchanged).

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

var ppHeader = []string{"URL", "Status", "Previous traffic", "Current traffic", "Traffic change", "Previous traffic cost",
	"Current traffic cost", "Traffic cost change", "Previous # of keywords", "Current # of keywords", "Keywords change",
	"Previous # of ads", "Current # of ads", "Ads change", "Previous top keyword", "Current top keyword",
	"Previous top keyword: Country", "Current top keyword: Country", "Previous top keyword: Volume",
	"Current top keyword: Volume"}

const ppP = "TopPagesCompared/"

var ppFields = map[string]string{
	"url": "MergedPage/url", "set": "Diff/set", "ptraf": "PreviousPage/sum_traffic", "ctraf": "CurrentPage/sum_traffic",
	"dtraf": "Diff/traffic_diff", "pval": "PreviousPage/sum_value", "cval": "CurrentPage/sum_value", "dval": "Diff/value_diff",
	"pkw": "PreviousPage/keywords", "ckw": "CurrentPage/keywords", "pad": "PreviousPage/copies_count",
	"cad": "CurrentPage/copies_count", "ptk": "PreviousPage/top_keyword_text", "ctk": "CurrentPage/top_keyword_text",
	"ptc": "PreviousPage/top_keyword_country", "ctc": "CurrentPage/top_keyword_country",
	"pvol": "PreviousPage/top_keyword_volume", "cvol": "CurrentPage/top_keyword_volume",
}

func ppCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	titles := q.Get("titles") == "1"
	avg := q.Get("vol") == "average"
	if q.Get("hidden") != "" || (q.Get("vol") != "monthly" && !avg) {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	src.RawQuery = tmRewriteFor(src.Path, src.RawQuery)
	input := src.Query().Get("input")
	var ca struct {
		Args struct {
			Country string `json:"country"`
		} `json:"args"`
	}
	json.Unmarshal([]byte(input), &ca)
	byCountry := ca.Args.Country != "" && ca.Args.Country != "all"
	by, n, good := tpIndex(input)
	if !good {
		return nil, false
	}
	ix := map[string]int{}
	if titles { // only present on the page when the SERP-title view is on
		for k, f := range map[string]string{"ptit": "PreviousPage/top_keyword_best_position_title", "ctit": "CurrentPage/top_keyword_best_position_title"} {
			i, found := by[f]
			if !found {
				return nil, false
			}
			ix[k] = i
		}
	}
	avgField := map[string]string{"ptraf": "PreviousPage/sum_traffic_avg", "ctraf": "CurrentPage/sum_traffic_avg",
		"dtraf": "Diff/traffic_diff_avg", "pval": "PreviousPage/sum_value_avg", "cval": "CurrentPage/sum_value_avg",
		"dval": "Diff/value_diff_avg", "pvol": "PreviousPage/top_keyword_volume_avg", "cvol": "CurrentPage/top_keyword_volume_avg"}
	for k, f := range ppFields {
		if a, isAvg := avgField[k]; avg && isAvg {
			f = a
		}
		i, found := by[f]
		if !found {
			return nil, false
		}
		ix[k] = i
	}
	var d struct {
		TableData struct {
			Rows [][]any `json:"rows"`
		} `json:"tableData"`
	}
	if json.Unmarshal(body, &d) != nil {
		var top []json.RawMessage
		if json.Unmarshal(body, &top) != nil || len(top) != 2 || json.Unmarshal(top[1], &d) != nil {
			return nil, false
		}
	}
	if len(d.TableData.Rows) == 0 {
		return nil, false
	}
	// A country filter removes the two "top keyword: Country" columns; the title view adds two leading ones.
	shape := func(rec []string, a, b string) []string {
		if byCountry {
			rec = append(append([]string{}, rec[:16]...), rec[18:]...)
		}
		if titles {
			rec = append([]string{a, b}, rec...)
		}
		return rec
	}
	recs := [][]string{shape(ppHeader, "Previous title", "Current title")}
	for _, r := range d.TableData.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		s := func(k string) string { return okStr(g(k)) }
		num := func(k string) string { x, f := blNum(g(k)); ok = ok && f; return x }
		money := func(k string) string { x, f := tpMoney(g(k)); ok = ok && f; return x }
		country := func(k string) string {
			c := s(k)
			if c == "" {
				return ""
			}
			nme, found := okCountryName[c]
			ok = ok && found && !okCountryUnverified[c]
			return nme
		}
		// change of a whole-number pair: current - previous (a missing side counts as 0)
		delta := func(p, c string) string {
			a, _ := strconv.ParseInt(p, 10, 64)
			b, _ := strconv.ParseInt(c, 10, 64)
			if a == b {
				return "" // the official CSV leaves an unchanged count blank
			}
			return strconv.FormatInt(b-a, 10)
		}
		status := ""
		switch s("set") {
		case "both":
		case "right":
			status = "Removed"
		case "left":
			status = "New"
		default:
			return nil, false
		}
		pkw, ckw, pad, cad := num("pkw"), num("ckw"), num("pad"), num("cad")
		rec := []string{s("url"), status, num("ptraf"), num("ctraf"), num("dtraf"), money("pval"), money("cval"), money("dval"),
			pkw, ckw, delta(pkw, ckw), pad, cad, delta(pad, cad), s("ptk"), s("ctk"), country("ptc"), country("ctc"),
			num("pvol"), num("cvol")}
		for _, i := range []int{0, 14, 15} {
			if rec[i] != "" && strings.ContainsRune("=+-@\t\r", rune(rec[i][0])) {
				return nil, false
			}
		}
		for _, i := range []int{4, 7} {
			if rec[i] == "0" || rec[i] == "0.00" {
				rec[i] = "" // an unchanged value is blank in the official CSV
			}
		}
		if !ok {
			return nil, false
		}
		if titles {
			for _, t := range []string{s("ptit"), s("ctit")} {
				if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
					return nil, false
				}
			}
		}
		recs = append(recs, shape(rec, s("ptit"), s("ctit")))
	}
	return baEncodeCSV(mode, recs)
}
