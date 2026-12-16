package main

// Free "this page" export for Outgoing links (seLinks, GET, External). Same record layout as Backlinks
// with a different column set, so it reuses blRecord on a row padded with empty columns for the fields
// this report does not request, then picks the official 32 columns.

import (
	"encoding/json"
	"net/url"
)

var olHeader = []string{"Referring page title", "Referring page URL", "Language", "Platform", "Referring page HTTP code", "UR",
	"Referring domains", "Linked domains", "External links", "Page traffic", "Keywords", "Target URL", "Domain rating",
	"Left context", "Anchor", "Right context", "Redirect Chain URLs", "Redirect Chain status codes", "Type", "Is spam",
	"Content", "Nofollow", "UGC", "Sponsored", "Rendered", "Raw", "Discovered status", "First seen", "Last seen",
	"Page type", "Page category", "Links in group"}

// blRecord output index for each official column.
var olPick = []int{0, 1, 2, 3, 4, 6, 8, 9, 10, 11, 12, 13, 5, 14, 15, 16, 17, 18, 19, 20, 21, 22, 23, 24, 25, 26, 29, 30, 31, 34, 35, 36}

// olAbsent are blFields the report does not request; they are fed from padded nil columns.
var olAbsent = []string{"dtraffic", "lostReason", "drop", "author", "lastseen"}

func olFieldMap() map[string]string {
	f := map[string]string{}
	for k, v := range blFields {
		f[k] = v
	}
	for _, k := range olAbsent {
		delete(f, k)
	}
	delete(f, "dofollow") // not requested here and not used in the CSV
	f["dr"] = "Backlink|target|domain|DR"
	return f
}

func olCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	src.RawQuery = tmLinksRewriteQuery(src.RawQuery)
	input := src.Query().Get("input")
	var pr struct {
		Kind string `json:"link_kind"`
	}
	if json.Unmarshal([]byte(input), &pr) != nil || pr.Kind != "External" {
		return nil, false
	}
	ix, good := blIndexWith(input, olFieldMap())
	if !good {
		return nil, false
	}
	nShape := blShapeLen(input)
	for i, k := range olAbsent {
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
	recs := [][]string{olHeader}
	for _, r := range d.Data.Rows {
		if len(r) != nShape {
			return nil, false
		}
		padded := append(append([]any{}, r...), make([]any, len(olAbsent))...)
		full, ok := blRecord(padded, ix, len(padded))
		if !ok || len(full) != len(blHeader) {
			return nil, false
		}
		rec := make([]string, len(olPick))
		for i, k := range olPick {
			rec[i] = full[k]
		}
		recs = append(recs, rec)
	}
	return baEncodeCSV(mode, recs)
}
