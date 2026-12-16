package main

// Free "this page" export for Organic competitors (seGetOrganicCompetitors, GET). Shape-driven.

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

var ocHeader = []string{"Domain", "Competitor's keywords", "Common keywords", "Share", "Target's keywords", "DR",
	"Previous traffic", "Current  traffic", "Traffic change", "Previous traffic value", "Current traffic value",
	"Traffic value change", "Previous # of pages", "Current # of pages", "Pages change"}

// key -> [monthly, average] field ("Part/name").
var ocFields = map[string][2]string{
	"domain": {"CompetitorMerged/domain", "CompetitorMerged/domain"}, "mode": {"CompetitorMerged/group_mode", "CompetitorMerged/group_mode"},
	"kwc":      {"CompetitorMerged/keywords_competitor", "CompetitorMerged/keywords_competitor"},
	"kwcommon": {"CompetitorMerged/keywords_common", "CompetitorMerged/keywords_common"},
	"kwt":      {"CompetitorMerged/keywords_target", "CompetitorMerged/keywords_target"},
	"share":    {"CompetitorMerged/keywords_common_percent", "CompetitorMerged/keywords_common_percent"},
	"dr":       {"CompetitorMerged/dr", "CompetitorMerged/dr"},
	"ptr":      {"CompetitorPrevious/traffic_ml", "CompetitorPrevious/traffic_avg_ml"},
	"ctr":      {"CompetitorCurrent/traffic_ml", "CompetitorCurrent/traffic_avg_ml"},
	"dtr":      {"Diff/traffic_ml", "Diff/traffic_avg_ml"},
	"pcost":    {"CompetitorPrevious/cost_ml", "CompetitorPrevious/cost_avg_ml"},
	"ccost":    {"CompetitorCurrent/cost_ml", "CompetitorCurrent/cost_avg_ml"},
	"dcost":    {"Diff/cost_ml", "Diff/cost_avg_ml"},
	"ppg":      {"CompetitorPrevious/pages", "CompetitorPrevious/pages"},
	"cpg":      {"CompetitorCurrent/pages", "CompetitorCurrent/pages"},
	"dpg":      {"Diff/pages", "Diff/pages"},
}

func ocCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	col := 0
	switch q.Get("vol") {
	case "monthly":
	case "average":
		col = 1
	default:
		return nil, false
	}
	if q.Get("hidden") != "" {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	var in struct {
		Params struct {
			Shape []struct {
				FieldName []json.RawMessage `json:"field_name"`
			} `json:"shape"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(src.Query().Get("input")), &in) != nil {
		return nil, false
	}
	by := map[string]int{}
	for i, sh := range in.Params.Shape {
		var kind string
		var d struct {
			Field []string `json:"field"`
		}
		if len(sh.FieldName) != 2 || json.Unmarshal(sh.FieldName[0], &kind) != nil || kind != "Direct" ||
			json.Unmarshal(sh.FieldName[1], &d) != nil || len(d.Field) != 3 {
			return nil, false
		}
		by[d.Field[1]+"/"+d.Field[2]] = i
	}
	n := len(in.Params.Shape)
	ix := map[string]int{}
	for k, f := range ocFields {
		i, found := by[f[col]]
		if !found {
			return nil, false
		}
		ix[k] = i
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
	recs := [][]string{ocHeader}
	for _, r := range d.Rows.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
		money := func(k string) string { s, f := tpMoney(g(k)); ok = ok && f; return s }
		if okStr(g("mode")) != "domains" {
			return nil, false // other grouping modes: CSV not verified
		}
		dom := okStr(g("domain"))
		if dom == "" || strings.ContainsRune("=+-@\t\r", rune(dom[0])) {
			return nil, false
		}
		share, f := g("share").(float64)
		if !f {
			return nil, false
		}
		rec := []string{dom, num("kwc"), num("kwcommon"), strconv.FormatFloat(share, 'f', -1, 64) + "%", num("kwt"),
			num("dr"), num("ptr"), num("ctr"), num("dtr"), money("pcost"), money("ccost"), money("dcost"),
			num("ppg"), num("cpg"), num("dpg")}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
