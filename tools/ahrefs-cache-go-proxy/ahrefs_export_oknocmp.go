package main

// Free "this page" export for Organic keywords, By location view WITHOUT a comparison date ("Don't compare"):
// the page shape has no Previous* fields, so it is read by field name (the compare layout is
// okKeywordsRecord, 48 positional values).

import (
	"encoding/json"
	"net/url"
	"strings"
)

var oknHeader = []string{"Keyword", "Lists", "Country", "Location", "Language", "Entities", "Branded", "Local", "Navigational",
	"Informational", "Commercial", "Transactional", "SERP features", "Volume", "KD", "CPC", "Organic traffic", "Paid traffic",
	"Current position", "Current position kind", "Current URL", "Updated"}

const oknP = "Direct|Keywords|Keyword|"

func oknFields(col int) [][2]string {
	f := [][2]string{{"kw", "text"}, {"lists", "keyword_lists_export"}, {"cc", "country"}, {"lang", "attrs_languages"},
		{"ents", "entities_api"}, {"br", "is_branded"}, {"loc", "is_local"}, {"nav", "is_navigational"},
		{"inf", "is_informational"}, {"com", "is_commercial"}, {"tra", "is_transactional"}, {"sf", "serp_features"},
		{"kd", "difficulty"}, {"cpc", "cpc"}, {"pos", "best_position"}, {"url", "best_position_url"},
		{"kind", "best_position_kind"}, {"upd", "last_update"}}
	vol, traf, paid := "volume", "traffic_ml", "traffic_alt_new"
	if col == 1 {
		vol, traf, paid = "volume_avg", "traffic_avg_ml", "traffic_alt_avg_new"
	}
	f = append(f, [2]string{"vol", vol}, [2]string{"traf", traf}, [2]string{"paid", paid})
	out := make([][2]string, len(f))
	for i, p := range f {
		out[i] = [2]string{p[0], oknP + p[1]}
	}
	return out
}

func oknCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	col := 0
	switch q.Get("vol") {
	case "monthly":
	case "average":
		col = 1
	default:
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	input := src.Query().Get("input")
	ix, n, good := rdIndexFor([]byte(input), oknFields(col))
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
	recs := [][]string{oknHeader}
	for _, r := range d.Rows {
		if len(r) != n {
			return nil, false
		}
		g := func(k string) any { return r[ix[k]] }
		kw := okStr(g("kw"))
		if kw != "" && strings.ContainsRune("=+-@\t\r", rune(kw[0])) {
			return nil, false
		}
		if okStr(g("lists")) != "" {
			return nil, false
		}
		cc := okStr(g("cc"))
		loc, found := okCountryName[cc]
		if !found || okCountryUnverified[cc] {
			return nil, false
		}
		var langs []string
		if l, _ := g("lang").([]any); len(l) > 0 {
			for _, x := range l {
				nm, f := okLangName[okStr(x)]
				if !f {
					return nil, false
				}
				langs = append(langs, nm)
			}
		}
		var ents []string
		if l, _ := g("ents").([]any); len(l) > 0 {
			for _, e := range l {
				m, _ := e.(map[string]any)
				if m == nil {
					return nil, false
				}
				ents = append(ents, okStr(m["name"])+" ("+okStr(m["category"])+")")
			}
		}
		bools := make([]string, 0, 6)
		for _, k := range []string{"br", "loc", "nav", "inf", "com", "tra"} {
			b, f := okBool(g(k))
			if !f {
				return nil, false
			}
			bools = append(bools, b)
		}
		var feats []string
		if l, _ := g("sf").([]any); len(l) > 0 {
			for _, f := range l {
				nm, found := okSerpName[okStr(f)]
				if !found {
					return nil, false
				}
				feats = append(feats, nm)
			}
		}
		cpc, f1 := okCPC(okStr(g("cpc")))
		kind := okStr(g("kind"))
		if kind != "" && kind != "organic" && kind != "ai_overview" && kind != "image" && kind != "news" {
			return nil, false
		}
		upd, f2 := okDate(okStr(g("upd")))
		if !f1 || !f2 {
			return nil, false
		}
		rec := []string{kw, "", cc, loc, strings.Join(langs, ", "), strings.Join(ents, ", ")}
		rec = append(rec, bools...)
		rec = append(rec, strings.Join(feats, ", "), okStr(g("vol")), okStr(g("kd")), cpc, okStr(g("traf")), okStr(g("paid")),
			okStr(g("pos")), okKind(kind), okStr(g("url")), upd)
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
