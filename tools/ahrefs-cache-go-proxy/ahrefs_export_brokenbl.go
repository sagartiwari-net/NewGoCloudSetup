package main

// Free "this page" export for Broken backlinks (seBrokenBacklinks, GET). Same row layout as Backlinks
// with a few columns swapped, so it reuses blRecord and re-maps its output.

import (
	"encoding/json"
	"net/url"
)

var bbHeader = []string{"Referring page title", "Referring page URL", "Language", "Platform", "Referring page HTTP code",
	"Domain rating", "UR", "Domain traffic", "Referring domains", "Linked domains", "External links", "Page traffic",
	"Keywords", "Target URL", "Target page HTTP code", "Left context", "Anchor", "Right context",
	"Redirect Chain URLs", "Redirect Chain status codes", "Type", "Is spam", "Content", "Nofollow", "UGC",
	"Sponsored", "Rendered", "Raw", "Target checked", "Ref. page checked", "Author", "Page type", "Page category",
	"Links in group"}

func bbFields() map[string]string {
	f := map[string]string{}
	for k, v := range blFields {
		f[k] = v
	}
	delete(f, "lastseen") // not in this report's shape; filled from "visited" below (value unused)
	f["thttp"] = "Backlink|target|page_info|HTTP code"
	f["tchecked"] = "Backlink|target|page_info|last seen"
	return f
}

func bbCSV(mode string, body []byte, q url.Values) ([]byte, bool) {
	if q.Get("hidden") != "" {
		return nil, false
	}
	var top []json.RawMessage
	if json.Unmarshal(body, &top) != nil || len(top) != 2 {
		return nil, false
	}
	var d struct {
		Rows [][]any `json:"rows"`
	}
	if json.Unmarshal(top[1], &d) != nil || len(d.Rows) == 0 {
		return nil, false
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil {
		return nil, false
	}
	input := src.Query().Get("input")
	ix, good := blIndexWith(input, bbFields())
	if !good {
		return nil, false
	}
	ix["lastseen"] = ix["visited"]
	n := blShapeLen(input)
	_, grouped := ix["count"]
	hdr := bbHeader
	if !grouped {
		hdr = bbHeader[:33]
	}
	recs := [][]string{hdr}
	for _, r := range d.Rows {
		bl, good := blRecord(r, ix, n)
		if !good {
			return nil, false
		}
		ok := true
		th, f := blNum(r[ix["thttp"]])
		ok = ok && f
		tc, f2 := okDate(okStr(r[ix["tchecked"]]))
		ok = ok && f2
		if !ok {
			return nil, false
		}
		out := make([]string, 0, 34)
		out = append(out, bl[:14]...)
		out = append(out, th)
		out = append(out, bl[14:27]...)
		out = append(out, tc, bl[31], bl[33], bl[34], bl[35])
		if grouped {
			out = append(out, bl[36])
		}
		recs = append(recs, out)
	}
	return baEncodeCSV(mode, recs)
}
