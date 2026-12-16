package main

// Outgoing links (GET /v4/seLinks, link_kind External): the page request has no Page type / Page category
// fields, but the official CSV does. We append them to the page's shape (Ahrefs accepts this for this
// call; the web UI only reads the columns it asked for, so the page is unchanged) and the cached page
// response then carries what the free export needs. Applied in proxyHandler and in tmFreeExport so the
// cache key is the same on both sides. Everything else about the request is left byte-for-byte alone.

import (
	"encoding/json"
	"net/url"
	"strings"
)

const tmLinksExtraShape = `,{"field_name":["Direct",{"field":["Backlink","source","page","page","page_types_api"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["Backlink","source","page","page","page_categories_api"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["Backlink","source","page","page","ml_categories_json"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["Backlink","source","link","link crawl","discovered status"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["Backlink","source","domain name","is spam"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["Backlink","source","page","crawl","HTTP code"],"modifier":null}],"alias":null}`

// spliceShape appends extra (",{...}") to the single "shape":[...] array of an input JSON, leaving every other
// byte untouched; ok is false when the layout is not exactly one shape array.
func spliceShape(in, extra string) (string, bool) {
	i := strings.Index(in, `"shape":[`)
	if i < 0 || strings.Count(in, `"shape":[`) != 1 {
		return "", false
	}
	start := i + len(`"shape":[`)
	depth, inStr, esc := 1, false, false
	for j := start; j < len(in); j++ {
		c := in[j]
		switch {
		case esc:
			esc = false
		case inStr:
			if c == '\\' {
				esc = true
			} else if c == '"' {
				inStr = false
			}
		case c == '"':
			inStr = true
		case c == '[':
			depth++
		case c == ']':
			depth--
			if depth == 0 {
				return in[:j] + extra + in[j:], true
			}
		}
	}
	return "", false
}

// tmLinksRewriteInput returns the input JSON with the extra shape fields appended, or ("", false) when the
// request is not an outgoing-links call, already has them, or has an unexpected layout.
func tmLinksRewriteInput(in string) (string, bool) {
	var probe struct {
		Kind   string `json:"link_kind"`
		Params struct {
			Shape []json.RawMessage `json:"shape"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(in), &probe) != nil || probe.Kind != "External" || len(probe.Params.Shape) == 0 ||
		strings.Contains(in, "page_types_api") {
		return "", false
	}
	return spliceShape(in, tmLinksExtraShape)
}

// tmLinksRewriteQuery applies the rewrite to a raw query string ("input=...") and returns it unchanged
// when it does not apply.
func tmLinksRewriteQuery(raw string) string { return tmRewriteQueryWith(raw, tmLinksRewriteInput) }

// tmInternalExtraShape: Page type / category and the source page HTTP code for Internal links.
const tmInternalExtraShape = `,{"field_name":["Direct",{"field":["Backlink","source","page","page","page_types_api"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["Backlink","source","page","page","page_categories_api"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["Backlink","source","page","page","ml_categories_json"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["Backlink","source","page","crawl","HTTP code"],"modifier":null}],"alias":null}`

func tmInternalRewriteInput(in string) (string, bool) {
	var probe struct {
		Dir    string `json:"linksDir"`
		Params struct {
			Shape []json.RawMessage `json:"shape"`
		} `json:"params"`
	}
	if json.Unmarshal([]byte(in), &probe) != nil || probe.Dir != "backlinks" || len(probe.Params.Shape) == 0 ||
		strings.Contains(in, "page_types_api") {
		return "", false
	}
	return spliceShape(in, tmInternalExtraShape)
}

// tmPaidExtraShape: previous organic traffic / position / kind for the Paid keywords page (the page already
// asks for the current side). Monthly and average traffic variants.
const tmPaidExtraShape = `,{"field_name":["Direct",{"field":["KeywordsCompared","PreviousKeyword","traffic_alt_new_ml"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["KeywordsCompared","PreviousKeyword","best_position_alt_new"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["KeywordsCompared","PreviousKeyword","best_position_kind_alt_new"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["KeywordsCompared","PreviousKeyword","traffic_alt_avg_new_ml"],"modifier":null}],"alias":null}`

func tmPaidRewriteInput(in string) (string, bool) {
	if !strings.Contains(in, `"KeywordsCompared"`) || strings.Contains(in, `"PreviousKeyword","traffic_alt_new_ml"`) {
		return "", false
	}
	return spliceShape(in, tmPaidExtraShape)
}

// tmLandingExtraShape: previous keywords / ads counts for Paid pages (the page asks only for the current side).
const tmLandingExtraShape = `,{"field_name":["Direct",{"field":["TopPagesCompared","PreviousPage","keywords"],"modifier":null}],"alias":null}` +
	`,{"field_name":["Direct",{"field":["TopPagesCompared","PreviousPage","copies_count"],"modifier":null}],"alias":null}`

func tmLandingRewriteInput(in string) (string, bool) {
	if !strings.Contains(in, `"TopPagesCompared"`) || strings.Contains(in, `"PreviousPage","copies_count"`) {
		return "", false
	}
	return spliceShape(in, tmLandingExtraShape)
}

// tmRewriteFor is the single entry point: it rewrites the query of the calls we extend, nothing else.
func tmRewriteFor(path, raw string) string {
	switch path {
	case "/v4/seLinks":
		return tmLinksRewriteQuery(raw)
	case "/v4/seInternalBacklinks":
		return tmRewriteQueryWith(raw, tmInternalRewriteInput)
	case "/v4/seGetTopLandingPages":
		return tmRewriteQueryWith(raw, tmLandingRewriteInput)
	case "/v4/seGetPaidKeywordsV2":
		return tmRewriteQueryWith(raw, tmPaidRewriteInput)
	}
	return raw
}

func tmRewriteQueryWith(raw string, fn func(string) (string, bool)) string {
	vals, err := url.ParseQuery(raw)
	if err != nil {
		return raw
	}
	in := vals.Get("input")
	out, ok := fn(in)
	if !ok {
		return raw
	}
	// keep the other parameters and their order; only the input value changes
	parts := strings.Split(raw, "&")
	for k, p := range parts {
		if strings.HasPrefix(p, "input=") {
			parts[k] = "input=" + url.QueryEscape(out)
		}
	}
	return strings.Join(parts, "&")
}
