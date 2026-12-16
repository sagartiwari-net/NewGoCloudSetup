package main

// Free "this page" export for Ads (seGetAds, GET, monthly). Previous traffic is current minus change.
// Anything unexpected (no previous/current side, odd numbers) refuses the whole page.

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

var adHeader = []string{"Ad title", "Ad display URL", "Ad description", "Status", "Total traffic", "Previous traffic",
	"Current traffic", "Traffic change", "Previous # of keywords", "Current # of keywords", "Keywords change",
	"Previous # of pages", "Current # of pages", "Pages change"}

const adP = "Direct|AdsCompared|"

var adFields = [][2]string{
	{"title", adP + "AdMerged|title"}, {"vis", adP + "AdMerged|url_visual"}, {"desc", adP + "AdMerged|description"},
	{"cKw", adP + "AdCurrent|keywords"}, {"cPg", adP + "AdCurrent|pages"}, {"pKw", adP + "AdPrevious|keywords"},
	{"pPg", adP + "AdPrevious|pages"}, {"cTr", adP + "AdCurrent|traffic"}, {"sum", adP + "SumTraffic|sum_traffic"},
	{"dTr", adP + "AdDiff|traffic_diff"}, {"dKw", adP + "AdDiff|keywords_diff"}, {"dPg", adP + "AdDiff|pages_diff"},
}

func adCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	avg := q.Get("vol") == "average"
	if q.Get("hidden") != "" || (q.Get("vol") != "monthly" && !avg) {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	fields := adFields
	if avg { // average volume reads the *_avg traffic fields
		fields = append([][2]string{}, adFields...)
		sub := map[string]string{"cTr": adP + "AdCurrent|traffic_avg", "sum": adP + "SumTraffic|sum_traffic_avg", "dTr": adP + "AdDiff|traffic_diff_avg"}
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
		Rows struct {
			Rows [][]any `json:"rows"`
		} `json:"rows"`
	}
	if json.Unmarshal(body, &top) != nil || len(top) != 2 || json.Unmarshal(top[1], &d) != nil || len(d.Rows.Rows) == 0 {
		return nil, false
	}
	recs := [][]string{adHeader}
	for _, r := range d.Rows.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		i64 := func(k string) (int64, bool) {
			s, isStr := g(k).(string)
			if !isStr {
				return 0, false
			}
			v, err := strconv.ParseInt(s, 10, 64)
			return v, err == nil
		}
		hasP, hasC := g("pKw") != nil, g("cKw") != nil
		if !hasP && !hasC {
			return nil, false
		}
		status := ""
		switch {
		case !hasP:
			status = "New"
		case !hasC:
			status = "Removed" // lost ad: only the previous side is filled
		}
		cTr, ok1 := i64("cTr")
		if !hasC {
			cTr, ok1 = 0, g("cTr") == nil
		}
		sum, ok2 := i64("sum")
		dTr, ok3 := i64("dTr")
		dKw, ok4 := i64("dKw")
		dPg, ok5 := i64("dPg")
		if !(ok1 && ok2 && ok3 && ok4 && ok5) {
			return nil, false
		}
		pTr, pKw, pPg, cKw, cPg := "", "", "", "", ""
		if hasP {
			p := cTr - dTr // lost ads: current is 0, so previous = -change
			if p < 0 {
				return nil, false
			}
			pTr = strconv.FormatInt(p, 10)
			k, a := i64("pKw")
			g2, b := i64("pPg")
			if !a || !b {
				return nil, false
			}
			pKw, pPg = strconv.FormatInt(k, 10), strconv.FormatInt(g2, 10)
		}
		if hasC {
			k, a := i64("cKw")
			g2, b := i64("cPg")
			if !a || !b {
				return nil, false
			}
			cKw, cPg = strconv.FormatInt(k, 10), strconv.FormatInt(g2, 10)
		}
		title, vis, desc := okStr(g("title")), okStr(g("vis")), okStr(g("desc"))
		for _, t := range []string{title, vis, desc} {
			if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
				return nil, false
			}
		}
		cTrS := strconv.FormatInt(cTr, 10)
		if !hasC {
			cTrS = ""
		}
		rec := []string{title, vis, desc, status, strconv.FormatInt(sum, 10), pTr, cTrS,
			strconv.FormatInt(dTr, 10), pKw, cKw, strconv.FormatInt(dKw, 10), pPg, cPg, strconv.FormatInt(dPg, 10)}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
