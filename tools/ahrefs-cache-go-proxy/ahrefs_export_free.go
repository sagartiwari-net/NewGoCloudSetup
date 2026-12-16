package main

import (
	"net/http"
	"net/url"
)

// Free "this page" export. The browser button calls /tm-free-csv?src=<page data call>&mode=csv-utf8.
// The CSV is rebuilt from the cached page response only; nothing goes to Ahrefs and nothing is billed
// (the path has no /v4/ prefix and no "Export" segment, so export metering never sees it).
// Strict: any value we cannot reproduce exactly makes it refuse, and the user uses the official Export.
// NOTE: the path must not contain "export" (any case): the export meter matches on it.
const tmFreeExportPath = "/tm-free-csv"

var tmFreeReports = map[string]func(mode string, body []byte, q url.Values) ([]byte, bool){
	"/v4/seBacklinks":             blCSV,
	"/v4/seRefdomains":            rdCSV,
	"/v4/seGetTopPages":           tpCSV,
	"/v4/seGetTopLandingPages":    ppCSV,
	"/v4/seGetAds":                adCSV,
	"/v4/seInternalBacklinks":     ilCSV,
	"/v4/seGetPaidKeywordsV2":     pkCSV,
	"/v4/seLinks":                 olCSV,
	"/v4/seLinkedAnchors":         oaCSV,
	"/v4/seCrawledPagesList":      cpCSV,
	"/v4/seLinkedDomains":         ldCSV,
	"/v4/seRefIPs":                ripCSV,
	"/v4/seAuthors":               auCSV,
	"/v4/seGetTopPagesByLinks":    blkCSV,
	"/v4/seGetOrganicCompetitors": ocCSV,
	"/v4/seGetOrganicPositions":   opCSV,
	"/v4/seBrokenBacklinks":       bbCSV,
	"/v4/seAnchors":               anCSV,
	"/v4/seGetOrganicKeywords": func(mode string, body []byte, q url.Values) ([]byte, bool) {
		if okGroupBy(q.Get("src")) == "global" {
			return okGlobalCSV(mode, body, q)
		}
		if okHasPrevious(q.Get("src")) {
			return okKeywordsCSVVol(mode, body, q.Get("vol"))
		}
		return oknCSV(mode, body, q) // no comparison date: the shape has no Previous* fields
	},
}

// tmFreeExport returns (csv, "") on success or (nil, reason).
func tmFreeExport(r *http.Request) ([]byte, string) {
	// Batch Analysis: our export replaces Ahrefs' own button (the page sends its baTable request body).
	if q := r.URL.Query(); q.Get("src") == "/v4/baTable" && r.Method == http.MethodPost {
		return tmBatchExport(q.Get("mode"), acReadBody(r))
	}
	if acInst == nil {
		return nil, "cache is off"
	}
	q := r.URL.Query()
	mode := q.Get("mode")
	if mode != "csv-utf8" && mode != "csv-utf16" {
		return nil, "unsupported format"
	}
	src, err := url.Parse(q.Get("src"))
	if err != nil || src.Path == "" {
		return nil, "bad request"
	}
	src.RawQuery = tmRewriteFor(src.Path, src.RawQuery) // same rewrite as the live request, so the cache key matches
	conv, found := tmFreeReports[src.Path]
	if !found {
		return nil, "free export is not available for this report yet"
	}
	// Some reports (e.g. Referring domains) call the API with POST: the page then sends that same
	// request body here (POST) and the cache key is built exactly like the original call's.
	method, reqBody := http.MethodGet, []byte(nil)
	if r.Method == http.MethodPost {
		method, reqBody = http.MethodPost, acReadBody(r)
	}
	req := &http.Request{Method: method, URL: src}
	cls := acClassify(req)
	if cls == "" {
		return nil, "this report is not cached"
	}
	body, _, hit := acInst.Get(cls, acMakeKey(req, reqBody))
	if !hit {
		return nil, "this page is not cached yet; reload it and try again"
	}
	if reqBody != nil {
		q.Set("_body", string(reqBody)) // POST reports: the converter needs the request shape
	}
	hidden := q.Get("hidden")
	q.Set("hidden", "")
	convMode := mode
	if hidden != "" {
		convMode = "csv-utf8" // hidden columns are cut from the UTF-8 CSV, then encoded as asked
	}
	out, ok := conv(convMode, body, q)
	if !ok {
		return nil, "this page has values the free export cannot reproduce exactly; use the Export button"
	}
	if hidden != "" {
		recs, good := tmHiddenApply(src.Path, hidden, out)
		if !good {
			return nil, "this page has values the free export cannot reproduce exactly; use the Export button"
		}
		if out, good = baEncodeCSV(mode, recs); !good {
			return nil, "this page has values the free export cannot reproduce exactly; use the Export button"
		}
	}
	return out, ""
}

func tmFreeExportHeaders(h http.Header, mode string) {
	if mode == "csv-utf16" {
		h.Set("Content-Type", "text/csv; charset=utf-16le")
	} else {
		h.Set("Content-Type", "text/csv; charset=utf-8")
	}
	h.Set("Content-Disposition", `attachment; filename="report.csv"`)
	h.Set("X-TM-Cache", "FREE-EXPORT")
}
