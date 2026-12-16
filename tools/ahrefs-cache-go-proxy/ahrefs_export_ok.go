package main

// Free "this page" export for Organic keywords: rebuilds the official CSV from the
// cached page response. STRICT: any value we have not verified against an official
// export makes the conversion fail (ok=false) so the caller falls back to official.

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Verified against official CSV exports only. Extend after each verification export.
// Verified against official CSVs: en fr es vi zh ja id uk th. ar he nl de ko come from the Ahrefs
// language filter list (same ISO naming as every verified one, 9 of 9 matched) but are not yet seen in a CSV.
var okLangName = map[string]string{"en": "English", "fr": "French", "es": "Spanish", "vi": "Vietnamese",
	"zh": "Chinese", "ja": "Japanese", "id": "Indonesian", "uk": "Ukrainian", "th": "Thai",
	"pt": "Portuguese", "ar": "Arabic", "he": "Hebrew", "nl": "Dutch", "de": "German", "ko": "Korean"}
var okSerpName = map[string]string{
	"ai_overview": "AI Overview", "question": "People also ask", "sitelink": "Sitelinks",
	"video": "Videos", "image_th": "Thumbnail", "image": "Image pack", "knowledge_panel": "Knowledge panel", "snippet": "Featured snippet", "knowledge_card": "Knowledge card", "local_pack": "Local pack", "discussion": "Discussions and forums", "video_th": "Video preview", "news": "Top stories",
	"paid_top": "Top ads", "paid_bottom": "Bottom ads", "paid_sitelink": "Paid sitelinks",
}

var okKeywordsHeader = []string{"Keyword", "Lists", "Country", "Location", "Language", "Entities", "Branded", "Local",
	"Navigational", "Informational", "Commercial", "Transactional", "SERP features", "Volume", "KD", "CPC",
	"Previous organic traffic", "Current organic traffic", "Organic traffic change", "Current paid traffic",
	"Previous position", "Current position", "Position change", "Previous position kind", "Previous URL",
	"Current position kind", "Current URL", "Previous date", "Current date"}

func okStr(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	}
	return fmt.Sprint(v)
}

func okBool(v any) (string, bool) {
	b, isb := v.(bool)
	if !isb {
		return "", false
	}
	if b {
		return "true", true
	}
	return "false", true
}

func okDate(s string) (string, bool) {
	if s == "" {
		return "", true
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return "", false
	}
	return t.UTC().Format("2006-01-02 15:04:05"), true
}

func okCPC(s string) (string, bool) {
	if s == "" {
		return "", true
	}
	var c int64
	if _, err := fmt.Sscanf(s, "%d", &c); err != nil {
		return "", false
	}
	return fmt.Sprintf("%d.%02d", c/100, c%100), true
}

// okKeywordsRecord converts one page row (48 values) into the 29 CSV fields.
func okKeywordsRecord(r []any, monthly bool) ([]string, bool) {
	if len(r) != 48 {
		return nil, false
	}
	out := make([]string, 29)
	out[0] = okStr(r[1])
	if out[0] != "" && strings.ContainsRune("=+-@\t\r", rune(out[0][0])) {
		return nil, false // formula-looking keyword: official escaping not verified for this report
	}
	if okStr(r[3]) != "" {
		return nil, false // Lists: format unverified
	}
	cc := okStr(r[2])
	loc, found := okCountryName[cc]
	if !found || okCountryUnverified[cc] {
		return nil, false
	}
	out[2], out[3] = cc, loc
	if l, _ := r[4].([]any); len(l) > 0 {
		// Several languages are joined in API order ("German, English"), verified on one official row.
		var names []string
		for _, x := range l {
			n, found := okLangName[okStr(x)]
			if !found {
				return nil, false
			}
			names = append(names, n)
		}
		out[4] = strings.Join(names, ", ")
	}
	var ents []string
	if l, _ := r[11].([]any); len(l) > 0 {
		for _, e := range l {
			m, _ := e.(map[string]any)
			if m == nil {
				return nil, false
			}
			ents = append(ents, okStr(m["name"])+" ("+okStr(m["category"])+")")
		}
	}
	out[5] = strings.Join(ents, ", ")
	for i := 0; i < 6; i++ {
		b, good := okBool(r[12+i])
		if !good {
			return nil, false
		}
		out[6+i] = b
	}
	var feats []string
	if l, _ := r[18].([]any); len(l) > 0 {
		for _, f := range l {
			n, found := okSerpName[okStr(f)]
			if !found {
				return nil, false
			}
			feats = append(feats, n)
		}
	}
	out[12] = strings.Join(feats, ", ")
	// Volume mode changes which columns the official CSV reads: monthly uses the monthly volume and
	// monthly traffic fields, average uses the "_avg" ones.
	vol, curT, prevT, diffT, paidT := 20, 24, 27, 28, 31
	if monthly {
		vol, curT, prevT, diffT, paidT = 19, 23, 25, 26, 30
	}
	out[13], out[14] = okStr(r[vol]), okStr(r[21])
	var good bool
	if out[15], good = okCPC(okStr(r[22])); !good {
		return nil, false
	}
	out[16], out[17], out[18] = okStr(r[prevT]), okStr(r[curT]), okStr(r[diffT])
	out[19] = okStr(r[paidT]) // current paid traffic
	curPos, prevPos := okStr(r[32]), okStr(r[33])
	out[20], out[21] = prevPos, curPos
	switch {
	case prevPos != "" && curPos == "":
		out[22] = "Lost"
	case prevPos == "" && curPos != "":
		out[22] = "New"
	case prevPos != "" && curPos != "":
		var pv, cv int
		if _, e1 := fmt.Sscanf(prevPos, "%d", &pv); e1 != nil {
			return nil, false
		}
		if _, e2 := fmt.Sscanf(curPos, "%d", &cv); e2 != nil {
			return nil, false
		}
		if pv != cv {
			out[22] = fmt.Sprint(pv - cv)
		}
	}
	for _, k := range []int{37, 42} {
		if s := okStr(r[k]); s != "" && s != "organic" && s != "ai_overview" && s != "image" && s != "news" {
			return nil, false // other position kinds: unverified
		}
	}
	out[23], out[25] = okKind(okStr(r[37])), okKind(okStr(r[42]))
	out[24], out[26] = okStr(r[35]), okStr(r[40])
	if out[27], good = okDate(okStr(r[29])); !good {
		return nil, false
	}
	if curPos != "" {
		if out[28], good = okDate(okStr(r[46])); !good {
			return nil, false
		}
	}
	return out, true
}

// okKeywordsCSV builds the official-format CSV from a cached ["Ok",{rows}] body.
func okKeywordsCSV(mode string, body []byte) ([]byte, bool) {
	return okKeywordsCSVVol(mode, body, "average")
}

// okKeywordsCSVVol: vol is the report's volume mode ("average" or "monthly"); anything else is refused.
func okKeywordsCSVVol(mode string, body []byte, vol string) ([]byte, bool) {
	if vol != "average" && vol != "monthly" {
		return nil, false
	}
	var env []json.RawMessage
	if json.Unmarshal(body, &env) != nil || len(env) < 2 {
		return nil, false
	}
	var d struct {
		Rows [][]any `json:"rows"`
	}
	if json.Unmarshal(env[1], &d) != nil || len(d.Rows) == 0 {
		return nil, false
	}
	recs := [][]string{okKeywordsHeader}
	for _, r := range d.Rows {
		rec, good := okKeywordsRecord(r, vol == "monthly")
		if !good {
			return nil, false
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}

func okKind(k string) string {
	switch k {
	case "ai_overview":
		return "AI Overview"
	case "image":
		return "Image pack"
	case "news":
		return "Top stories"
	}
	return ""
}
