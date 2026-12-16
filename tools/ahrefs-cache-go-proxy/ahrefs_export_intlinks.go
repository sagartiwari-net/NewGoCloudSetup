package main

// Free "this page" export for Internal links, Backlinks tab (seInternalBacklinks, GET, grouped). Same
// record layout as Backlinks/Outgoing links: reuses blRecord on a padded row, then picks the official columns.

import (
	"encoding/json"
	"net/url"
)

var ilHeader = []string{"Referring page title", "Referring page URL", "Language", "Platform", "Referring page HTTP code", "UR",
	"Referring domains", "Linked domains", "External links", "Page traffic", "Keywords", "Target URL", "Target page HTTP code",
	"Left context", "Anchor", "Right context", "Type", "Content", "Nofollow", "UGC", "Sponsored", "Rendered", "Raw",
	"First seen", "Last seen", "Author", "Page type", "Page category", "Links in group"}

// blRecord output index per official column; -1 = the target page HTTP code (read directly).
var ilPick = []int{0, 1, 2, 3, 4, 6, 8, 9, 10, 11, 12, 13, -1, 14, 15, 16, 19, 21, 22, 23, 24, 25, 26, 30, 31, 33, 34, 35, 36}

// ilAbsent: blFields this report does not request, fed from padded columns (spam is never printed here
// but blRecord parses it as a bool).
var ilAbsent = []string{"dtraffic", "dr", "spam", "disc", "lostReason", "drop", "lastseen"}

func ilFieldMap() map[string]string {
	f := map[string]string{}
	for k, v := range blFields {
		f[k] = v
	}
	for _, k := range ilAbsent {
		delete(f, k)
	}
	delete(f, "dofollow")
	return f
}

func ilCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	src.RawQuery = tmRewriteFor(src.Path, src.RawQuery)
	input := src.Query().Get("input")
	var pr struct {
		Dir string `json:"linksDir"`
	}
	if json.Unmarshal([]byte(input), &pr) != nil || pr.Dir != "backlinks" {
		return nil, false
	}
	ix, good := blIndexWith(input, ilFieldMap())
	if !good {
		return nil, false
	}
	_, grouped := ix["count"]
	pick, hdr := ilPick, ilHeader
	if !grouped { // all-links view: no "Links in group" column
		pick, hdr = ilPick[:len(ilPick)-1], ilHeader[:len(ilHeader)-1]
	}
	var shapeIn struct {
		Params struct {
			Shape []struct {
				FieldName []json.RawMessage `json:"field_name"`
			} `json:"shape"`
		} `json:"params"`
	}
	json.Unmarshal([]byte(input), &shapeIn)
	thttp := -1
	for i, sh := range shapeIn.Params.Shape {
		var kind string
		var d struct {
			Field []string `json:"field"`
		}
		if len(sh.FieldName) == 2 && json.Unmarshal(sh.FieldName[0], &kind) == nil && kind == "Direct" &&
			json.Unmarshal(sh.FieldName[1], &d) == nil && len(d.Field) == 4 && d.Field[1] == "target" && d.Field[2] == "page_info" &&
			d.Field[3] == "HTTP code" {
			thttp = i
		}
	}
	if thttp < 0 {
		return nil, false
	}
	nShape := len(shapeIn.Params.Shape)
	for i, k := range ilAbsent {
		ix[k] = nShape + i
	}
	var top []json.RawMessage
	var d struct {
		Data struct {
			Rows [][]any `json:"rows"`
		} `json:"data"`
	}
	if json.Unmarshal(body, &top) != nil || len(top) != 2 || json.Unmarshal(top[1], &d) != nil || len(d.Data.Rows) == 0 {
		return nil, false
	}
	recs := [][]string{hdr}
	for _, r := range d.Data.Rows {
		if len(r) != nShape {
			return nil, false
		}
		pad := make([]any, len(ilAbsent))
		for i, k := range ilAbsent {
			if k == "spam" {
				pad[i] = false
			}
		}
		padded := append(append([]any{}, r...), pad...)
		full, ok := blRecord(padded, ix, len(padded))
		want := len(blHeader)
		if !grouped {
			want--
		}
		if !ok || len(full) != want {
			return nil, false
		}
		rec := make([]string, len(pick))
		for i, k := range pick {
			if k < 0 {
				rec[i] = okStr(r[thttp])
			} else {
				rec[i] = full[k]
			}
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
