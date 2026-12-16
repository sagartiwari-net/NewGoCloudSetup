package main

// Free "this page" export for the Top pages report (seGetTopPages). Shape-driven: every value is read
// by its field name from the page request, so a different shape (or an unknown value) refuses.

import (
	"encoding/json"
	"fmt"
	"log"
	"net/url"
	"strconv"
	"strings"
)

var tpHeader = []string{"URL", "Status", "AI responses: All platforms", "UR", "Previous traffic", "Current traffic",
	"Traffic change", "Previous traffic value", "Current traffic value", "Traffic value change",
	"Current referring domains", "Previous # of keywords", "Current # of keywords", "Keywords change",
	"Previous top keyword", "Current top keyword", "Previous top keyword: Country", "Current top keyword: Country",
	"Previous top keyword: Volume", "Current top keyword: Volume", "Previous top keyword: Position",
	"Current top keyword: Position", "Top keyword: Position change", "Page type"}

// tpFields: key -> [monthly field, average field] (TopPagesCompared/<Part>/<name>).
var tpFields = map[string][2]string{
	"url": {"MergedPage/url", "MergedPage/url"}, "set": {"Diff/set", "Diff/set"},
	"ai": {"MergedPage/ai_citations_all", "MergedPage/ai_citations_all"}, "ur": {"MergedPage/page_ur", "MergedPage/page_ur"},
	"ptraf": {"PreviousPage/sum_traffic_ml", "PreviousPage/sum_traffic_avg_ml"},
	"ctraf": {"CurrentPage/sum_traffic_ml", "CurrentPage/sum_traffic_avg_ml"},
	"dtraf": {"Diff/traffic_diff_ml", "Diff/traffic_diff_avg_ml"},
	"pval":  {"PreviousPage/sum_value_ml", "PreviousPage/sum_value_avg_ml"},
	"cval":  {"CurrentPage/sum_value_ml", "CurrentPage/sum_value_avg_ml"},
	"dval":  {"Diff/value_diff_ml", "Diff/value_diff_avg_ml"},
	"refd":  {"MergedPage/page_ref_domains", "MergedPage/page_ref_domains"},
	"pkw":   {"PreviousPage/keywords", "PreviousPage/keywords"}, "ckw": {"CurrentPage/keywords", "CurrentPage/keywords"},
	"dkw":   {"Diff/keywords_diff", "Diff/keywords_diff"},
	"ptk":   {"PreviousPage/top_keyword_text", "PreviousPage/top_keyword_avg_text"},
	"ctk":   {"CurrentPage/top_keyword_text", "CurrentPage/top_keyword_avg_text"},
	"ptc":   {"PreviousPage/top_keyword_country", "PreviousPage/top_keyword_avg_country"},
	"ctc":   {"CurrentPage/top_keyword_country", "CurrentPage/top_keyword_avg_country"},
	"pvol":  {"PreviousPage/top_keyword_volume", "PreviousPage/top_keyword_avg_volume"},
	"cvol":  {"CurrentPage/top_keyword_volume", "CurrentPage/top_keyword_avg_volume"},
	"ppos":  {"PreviousPage/top_keyword_best_position", "PreviousPage/top_keyword_avg_best_position"},
	"cpos":  {"CurrentPage/top_keyword_best_position", "CurrentPage/top_keyword_avg_best_position"},
	"pk":    {"PreviousPage/top_keyword_best_position_kind", "PreviousPage/top_keyword_avg_best_position_kind"},
	"ck":    {"CurrentPage/top_keyword_best_position_kind", "CurrentPage/top_keyword_avg_best_position_kind"},
	"dpos":  {"Diff/top_keyword_best_position_diff", "Diff/top_keyword_avg_best_position_diff"},
	"ptype": {"MergedPage/page_types_api", "MergedPage/page_types_api"},
}

func tpIndex(input string) (map[string]int, int, bool) {
	var in struct {
		Params struct {
			Shape []struct {
				FieldName []json.RawMessage `json:"field_name"`
			} `json:"shape"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(input), &in) != nil {
		return nil, 0, false
	}
	by := map[string]int{}
	for i, sh := range in.Params.Shape {
		var kind string
		if len(sh.FieldName) != 2 {
			return nil, 0, false
		}
		json.Unmarshal(sh.FieldName[0], &kind)
		var d struct {
			Field []string `json:"field"`
		}
		if kind != "Direct" || json.Unmarshal(sh.FieldName[1], &d) != nil || len(d.Field) != 3 || d.Field[0] != "TopPagesCompared" {
			return nil, 0, false
		}
		by[d.Field[1]+"/"+d.Field[2]] = i
	}
	return by, len(in.Params.Shape), true
}

// tpMoney: integer cents -> "123.45" (negative ok).
func tpMoney(v any) (string, bool) {
	s := okStr(v)
	if s == "" {
		return "", true
	}
	c, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return "", false
	}
	sign := ""
	if c < 0 {
		sign, c = "-", -c
	}
	return fmt.Sprintf("%s%d.%02d", sign, c/100, c%100), true
}

// posChange: the CSV prints previous - current position, and only when both sides have the same top keyword.
func posChange(pk, ck, pp, cp string) string {
	if pk == "" || pk != ck || pp == "" || cp == "" {
		return ""
	}
	a, e1 := strconv.Atoi(pp)
	b, e2 := strconv.Atoi(cp)
	if e1 != nil || e2 != nil {
		return ""
	}
	return strconv.Itoa(a - b)
}

func zeroBlank(x string) string {
	if x == "0" || x == "0.00" {
		return ""
	}
	return x
}

func tpCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	titles := q.Get("titles") == "1"
	if q.Get("hidden") != "" {
		log.Printf("[TP-REFUSE] 1")
		return nil, false // hidden columns / titles view change the official CSV
	}
	vol := q.Get("vol")
	col := 0 // monthly only
	switch vol {
	case "monthly":
	case "average":
		return nil, false // average mode: the official CSV picks different top keywords on ~1 in 8 rows (checked, not derivable from the page data)
	default:
		log.Printf("[TP-REFUSE] 2")
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		log.Printf("[TP-REFUSE] 3")
		return nil, false
	}
	by, n, good := tpIndex(src.Query().Get("input"))
	if !good {
		log.Printf("[TP-REFUSE] 4")
		return nil, false
	}
	ix := map[string]int{}
	if titles {
		for k, f := range map[string]string{"ptit": "PreviousPage/top_keyword_best_position_title", "ctit": "CurrentPage/top_keyword_best_position_title"} {
			i, found := by[f]
			if !found {
				return nil, false
			}
			ix[k] = i
		}
	}
	for k, f := range tpFields {
		i, found := by[f[col]]
		if !found {
			log.Printf("[TP-REFUSE] 5")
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
			log.Printf("[TP-REFUSE] 6")
			return nil, false
		}
	}
	// A country filter removes the two "top keyword: Country" columns from the official CSV.
	var ca struct {
		Args struct {
			Country string `json:"country"`
		} `json:"args"`
	}
	json.Unmarshal([]byte(src.Query().Get("input")), &ca)
	byCountry := ca.Args.Country != "" && ca.Args.Country != "all"
	drop := func(rec []string) []string {
		if !byCountry {
			return rec
		}
		return append(append([]string{}, rec[:16]...), rec[18:]...)
	}
	withTitles := func(rec []string, a, b string) []string {
		if !titles {
			return rec
		}
		return append([]string{a, b}, rec...)
	}
	recs := [][]string{withTitles(drop(tpHeader), "Previous title", "Current title")}
	for _, r := range d.TableData.Rows {
		if len(r) != n {
			log.Printf("[TP-REFUSE] 7")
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
			if !found || okCountryUnverified[c] {
				log.Printf("[TP-REFUSE] country %s", c)
			}
			ok = ok && found && !okCountryUnverified[c]
			return nme
		}
		status := ""
		switch s("set") {
		case "both":
		case "right":
			status = "Lost"
		case "left":
			status = "New"
		default:
			log.Printf("[TP-REFUSE] 8")
			return nil, false
		}
		// Position kinds other than organic/sitelink print no kind column; the position values print as-is.
		// With the SAME top keyword on both sides and a special kind, the change wording is unverified: refuse.
		for _, k := range []string{"pk", "ck"} {
			if x := s(k); x != "" && x != "organic" && x != "sitelink" && s("ptk") == s("ctk") {
				return nil, false
			}
		}
		ptype := ""
		if t := s("ptype"); t != "" {
			p, found := blPath(t)
			if !found {
				log.Printf("[TP-REFUSE] 10")
				return nil, false
			}
			ptype = p
		}
		rec := []string{s("url"), status, num("ai"), num("ur"), num("ptraf"), num("ctraf"), zeroBlank(num("dtraf")),
			money("pval"), money("cval"), zeroBlank(money("dval")), num("refd"), num("pkw"), num("ckw"), zeroBlank(num("dkw")),
			s("ptk"), s("ctk"), country("ptc"), country("ctc"), num("pvol"), num("cvol"), num("ppos"), num("cpos"),
			posChange(s("ptk"), s("ctk"), num("ppos"), num("cpos")), ptype}
		for _, i := range []int{0, 14, 15} {
			if rec[i] != "" && strings.ContainsRune("=+-@\t\r", rune(rec[i][0])) {
				log.Printf("[TP-REFUSE] 11")
				return nil, false // formula-looking text: escaping not verified here
			}
		}
		if titles {
			for _, t := range []string{s("ptit"), s("ctit")} {
				if t != "" && strings.ContainsRune("=+-@\t\r", rune(t[0])) {
					return nil, false
				}
			}
		}
		if !ok {
			log.Printf("[TP-REFUSE] row value %v", r[1])
			log.Printf("[TP-REFUSE] 12")
			return nil, false
		}
		recs = append(recs, withTitles(drop(rec), s("ptit"), s("ctit")))
	}
	return baEncodeCSV(mode, recs)
}
