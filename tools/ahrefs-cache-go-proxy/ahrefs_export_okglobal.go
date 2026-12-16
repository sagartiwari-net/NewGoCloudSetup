package main

// Free "this page" export for Organic keywords, GLOBAL view (groupBy "global", Keywords.KeywordGlobal.*).
// The By location view is okKeywordsCSVVol; the two are told apart by args.groupBy of the page request.

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
)

var okgHeader = []string{"Keyword", "Lists", "Volume", "Organic traffic", "Paid traffic", "Average position", "Locations",
	"Top location", "Top location code", "Top location's volume", "Top location's traffic"}

const okgP = "Keywords/KeywordGlobal/"

// field per volume mode: [monthly, average]
var okgFields = map[string][2]string{
	"kw": {"text", "text"}, "lists": {"keyword_lists_export", "keyword_lists_export"}, "vol": {"volume", "volume_avg"},
	"traf": {"traffic_ml", "traffic_avg_ml"}, "paid": {"traffic_alt_new", "traffic_alt_avg_new"},
	"pos": {"average_position", "average_position"}, "loc": {"locations_count", "locations_count"},
	"tc": {"top_country_ml", "top_country_ml"}, "tvol": {"top_volume_ml", "top_volume_avg_ml"},
	"ttraf": {"top_traffic_ml", "top_traffic_avg_ml"},
}

// okGroupBy returns the page request's groupBy ("" when it is not an organic keywords request).
func okGroupBy(src string) string {
	u, err := url.Parse(src)
	if err != nil {
		return ""
	}
	var in struct {
		Args struct {
			GroupBy string `json:"groupBy"`
		} `json:"args"`
	}
	json.Unmarshal([]byte(u.Query().Get("input")), &in)
	return in.Args.GroupBy
}

func okGlobalCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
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
	var req struct {
		Args struct {
			GroupBy string `json:"groupBy"`
		} `json:"args"`
	}
	if json.Unmarshal([]byte(input), &req) != nil || req.Args.GroupBy != "global" {
		return nil, false
	}
	fields := make([][2]string, 0, len(okgFields))
	for k, f := range okgFields {
		fields = append(fields, [2]string{k, "Direct|Keywords|KeywordGlobal|" + f[col]})
	}
	ix, n, good := rdIndexFor([]byte(input), fields)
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
	recs := [][]string{okgHeader}
	for _, r := range d.Rows {
		if len(r) != n {
			return nil, false
		}
		ok := true
		g := func(k string) any { return r[ix[k]] }
		num := func(k string) string { s, f := blNum(g(k)); ok = ok && f; return s }
		pos := ""
		switch v := g("pos").(type) {
		case float64:
			pos = strconv.FormatFloat(v, 'f', 2, 64)
		case nil:
		default:
			return nil, false
		}
		code := okStr(g("tc"))
		name, found := okCountryName[code]
		if !found || okCountryUnverified[code] {
			return nil, false
		}
		kw, lists := okStr(g("kw")), okStr(g("lists"))
		if kw == "" || (len(kw) > 0 && (kw[0] == '=' || kw[0] == '+' || kw[0] == '-' || kw[0] == '@')) {
			return nil, false
		}
		rec := []string{kw, lists, num("vol"), num("traf"), num("paid"), pos, num("loc"), name, code, num("tvol"), num("ttraf")}
		if !ok {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}

// okHasPrevious: whether the page request asks for the previous (comparison) side of the keywords.
func okHasPrevious(src string) bool {
	u, err := url.Parse(src)
	if err != nil {
		return true
	}
	return strings.Contains(u.Query().Get("input"), `"PreviousKeyword"`)
}
