package main

// Free "this page" export for Organic positions (seGetOrganicPositions, GET). Shape-driven: values are
// read by field name from the page request; anything unexpected refuses.

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

var opHeader = []string{"Keyword", "Lists", "Country", "Language", "Entities", "Branded", "Local", "Navigational",
	"Informational", "Commercial", "Transactional", "SERP features", "Volume", "KD", "CPC",
	"Previous organic traffic", "Current organic traffic", "Organic traffic change", "Previous position",
	"Current position", "Position change", "Position kind", "URL", "Previous date", "Current date"}

// key -> [average field, monthly field] under PositionsCompared/.
var opFields = map[string][2]string{
	"kw": {"MergedPosition/text", "MergedPosition/text"}, "cc": {"MergedPosition/country", "MergedPosition/country"},
	"url": {"MergedPosition/raw_url", "MergedPosition/raw_url"}, "lists": {"MergedPosition/keyword_lists_export", "MergedPosition/keyword_lists_export"},
	"langs": {"MergedPosition/attrs_languages", "MergedPosition/attrs_languages"},
	"ents":  {"MergedPosition/entities_export", "MergedPosition/entities_export"},
	"brand": {"MergedPosition/attrs_branded", "MergedPosition/attrs_branded"}, "local": {"MergedPosition/attrs_local", "MergedPosition/attrs_local"},
	"nav":  {"MergedPosition/attrs_navigational", "MergedPosition/attrs_navigational"},
	"info": {"MergedPosition/attrs_informational", "MergedPosition/attrs_informational"},
	"comm": {"MergedPosition/attrs_commercial", "MergedPosition/attrs_commercial"},
	"tran": {"MergedPosition/attrs_transactional", "MergedPosition/attrs_transactional"},
	"serp": {"MergedPosition/serp_features", "MergedPosition/serp_features"},
	"vol":  {"MergedPosition/volume_avg", "MergedPosition/volume"}, "kd": {"MergedPosition/difficulty", "MergedPosition/difficulty"},
	"cpc":  {"MergedPosition/cpc", "MergedPosition/cpc"},
	"curT": {"CurrentPosition/traffic_avg_ml", "CurrentPosition/traffic_ml"},
	"prvT": {"PreviousPosition/traffic_avg_ml", "PreviousPosition/traffic_ml"},
	"dT":   {"Diff/traffic_avg_ml", "Diff/traffic_ml"},
	"cpos": {"CurrentPosition/position", "CurrentPosition/position"}, "ppos": {"PreviousPosition/position", "PreviousPosition/position"},
	"kind": {"MergedPosition/position_kind", "MergedPosition/position_kind"},
	"pdt":  {"PreviousPosition/last_update", "PreviousPosition/last_update"}, "cdt": {"Keyword/last_update", "Keyword/last_update"},
}

func opCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	col := 0
	switch q.Get("vol") {
	case "average":
	case "monthly":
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
			json.Unmarshal(sh.FieldName[1], &d) != nil || len(d.Field) != 3 || d.Field[0] != "PositionsCompared" {
			return nil, false
		}
		by[d.Field[1]+"/"+d.Field[2]] = i
	}
	n := len(in.Params.Shape)
	ix := map[string]int{}
	for k, f := range opFields {
		i, found := by[f[col]]
		if !found {
			return nil, false
		}
		ix[k] = i
	}
	var top []json.RawMessage
	var d struct {
		Rows [][]any `json:"rows"`
	}
	if json.Unmarshal(body, &top) != nil || len(top) != 2 || json.Unmarshal(top[1], &d) != nil || len(d.Rows) == 0 {
		return nil, false
	}
	recs := [][]string{opHeader}
	for _, r := range d.Rows {
		rec, good := opRecord(r, ix, n)
		if !good {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}

func opList(v any) []string {
	var out []string
	l, _ := v.([]any)
	for _, x := range l {
		out = append(out, okStr(x))
	}
	return out
}

func opRecord(r []any, ix map[string]int, n int) ([]string, bool) {
	if len(r) != n {
		return nil, false
	}
	g := func(k string) any { return r[ix[k]] }
	s := func(k string) string { return okStr(g(k)) }
	kw := s("kw")
	if kw != "" && strings.ContainsRune("=+-@\t\r", rune(kw[0])) {
		return nil, false
	}
	if len(opList(g("lists"))) > 0 {
		return nil, false // Lists format unverified
	}
	cc := s("cc")
	if _, found := okCountryName[cc]; !found || okCountryUnverified[cc] {
		return nil, false
	}
	var langs []string
	for _, c := range opList(g("langs")) {
		nm, found := okLangName[c]
		if !found {
			return nil, false
		}
		langs = append(langs, nm)
	}
	var feats []string
	for _, f := range opList(g("serp")) {
		nm, found := okSerpName[f]
		if !found {
			return nil, false
		}
		feats = append(feats, nm)
	}
	var bools []string
	for _, k := range []string{"brand", "local", "nav", "info", "comm", "tran"} {
		b, good := okBool(g(k))
		if !good {
			return nil, false
		}
		bools = append(bools, b)
	}
	cpc, good := okCPC(s("cpc"))
	if !good {
		return nil, false
	}
	curPos, prevPos := s("cpos"), s("ppos")
	change := ""
	switch {
	case prevPos != "" && curPos == "":
		change = "Lost"
	case prevPos == "" && curPos != "":
		change = "New"
	case prevPos != "" && curPos != "":
		var pv, cv int
		if _, e := fmt.Sscanf(prevPos, "%d", &pv); e != nil {
			return nil, false
		}
		if _, e := fmt.Sscanf(curPos, "%d", &cv); e != nil {
			return nil, false
		}
		if pv != cv {
			change = fmt.Sprint(pv - cv)
		}
	}
	kind := ""
	switch s("kind") {
	case "organic":
		kind = "Organic"
	case "sitelink":
		kind = "Sitelinks"
	case "ai_overview", "image", "news":
		kind = okKind(s("kind"))
	case "":
	default:
		return nil, false
	}
	pd, ok1 := okDate(s("pdt"))
	cd := ""
	ok2 := true
	if curPos != "" {
		cd, ok2 = okDate(s("cdt"))
	}
	if !ok1 || !ok2 {
		return nil, false
	}
	rec := []string{kw, "", cc, strings.Join(langs, ", "), strings.Join(opList(g("ents")), ", ")}
	rec = append(rec, bools...)
	rec = append(rec, strings.Join(feats, ", "), s("vol"), s("kd"), cpc, s("prvT"), s("curT"), s("dT"),
		prevPos, curPos, change, kind, s("url"), pd, cd)
	return rec, true
}
