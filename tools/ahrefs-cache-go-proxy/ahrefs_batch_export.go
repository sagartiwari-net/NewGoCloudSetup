package main

// Batch Analysis CSV export built from our own stored rows. The official export only takes a
// signed_input (a signature over the exact list Ahrefs answered), so a table assembled from cached
// rows could not be exported correctly (the CSV held only the rows Ahrefs itself had answered).
// For merged answers we therefore hand the page our own self-describing blob ("tm-local") and turn
// the export request into a CSV from the stored rows. The blob never reaches Ahrefs.

import (
	"bytes"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	filecache "ahrefs-proxy/barstore"
)

const baLocalSig = "tm-local"

var baCSVHeader = []string{"#", "Target", "Mode", "IP", "Protocol", "URL Rating", "Domain Rating", "Ahrefs Rank",
	"Organic / Total Keywords", "Organic / Keywords (Top 3)", "Organic / Keywords (4-10)", "Organic / Keywords (11-20)",
	"Organic / Keywords (21-50)", "Organic / Keywords (51+)", "Organic / Traffic", "Organic / Value", "Organic / Top Countries",
	"Paid / Keywords", "Paid / Ads", "Paid / Traffic", "Paid / Cost",
	"Ref. domains / All", "Ref. domains / Followed", "Ref. domains / Not followed",
	"Ref. IPs / IPs", "Ref. IPs / Subnets",
	"Backlinks / All", "Backlinks / Followed", "Backlinks / Not followed", "Backlinks / Redirects", "Backlinks / Internal",
	"Outgoing domains / Followed", "Outgoing domains / All time", "Outgoing links / Followed", "Outgoing links / All time"}

// baLocalBlob is the signed_input value handed to the page for a merged list.
func baLocalBlob(targets []json.RawMessage, filter json.RawMessage) json.RawMessage {
	in := map[string]any{"targets": targets}
	if len(filter) > 0 {
		in["filter"] = filter
	}
	blob := map[string]any{"input": in, "signatureInfo": map[string]string{
		"notAfter": time.Now().Add(47 * time.Hour).UTC().Format("2006-01-02T15:04:05Z"), "signature": baLocalSig}}
	b, _ := json.Marshal(blob)
	s, _ := json.Marshal(string(b)) // signed_input is a JSON string holding JSON
	return s
}

func baSome(row map[string]json.RawMessage, key string) (any, bool) {
	var a []json.RawMessage
	if json.Unmarshal(row[key], &a) != nil || len(a) != 2 {
		return nil, false
	}
	var s string
	if json.Unmarshal(a[1], &s) == nil {
		return s, true
	}
	var f float64
	if json.Unmarshal(a[1], &f) == nil {
		return f, true
	}
	return nil, false
}

func baNum(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func baField(row map[string]json.RawMessage, key string) string {
	v, ok := baSome(row, key)
	if !ok {
		return ""
	}
	return baNum(v)
}

// baCents: the API carries money in cents, the CSV in dollars.
func baCents(row map[string]json.RawMessage, key string) string {
	v, ok := baSome(row, key)
	if !ok {
		return ""
	}
	f, _ := v.(float64)
	if s, isStr := v.(string); isStr {
		f, _ = strconv.ParseFloat(s, 64)
	}
	n := int64(f + 0.5)
	return fmt.Sprintf("%d.%02d", n/100, n%100) // the CSV always has two decimals
}

func baCountries(row map[string]json.RawMessage) string {
	var list [][]json.RawMessage
	if json.Unmarshal(row["org_traffic_top_by_country"], &list) != nil {
		return ""
	}
	var parts []string
	for _, p := range list {
		if len(p) != 2 {
			continue
		}
		var cc string
		var n float64
		json.Unmarshal(p[0], &cc)
		json.Unmarshal(p[1], &n)
		parts = append(parts, fmt.Sprintf("(%s, %s)", cc, strconv.FormatFloat(n, 'f', -1, 64)))
	}
	return strings.Join(parts, ", ")
}

func baCSVRecord(i int, row map[string]json.RawMessage) []string {
	var t baTargetT
	var wrap struct {
		Target baTargetT `json:"target"`
	}
	b, _ := json.Marshal(row)
	json.Unmarshal(b, &wrap)
	t = wrap.Target
	f := func(k string) string { return baField(row, k) }
	return []string{strconv.Itoa(i), t.Target, t.Mode, f("ip"), t.Protocol, f("ur"), f("dr"), f("ar"),
		f("org_keywords"), f("org_top_1_3_keywords"), f("org_top_4_10_keywords"), f("org_top_11_20_keywords"),
		f("org_top_21_50_keywords"), f("org_top_51_inf_keywords"), f("org_traffic"), baCents(row, "org_value"), baCountries(row),
		f("paid_keywords"), f("paid_ads"), f("paid_traffic"), baCents(row, "paid_value"),
		f("refdomains"), f("refdomains_dofollow"), f("refdomains_nofollow"),
		f("refips"), f("refips_subnets"),
		f("backlinks"), f("backlinks_dofollow"), f("backlinks_nofollow"), f("backlinks_redirect"), f("backlinks_internal"),
		f("linked_domains_dofollow"), f("linked_domains"), f("links_dofollow"), f("links")}
}

func baEncodeCSV(mode string, recs [][]string) ([]byte, bool) {
	switch mode {
	case "csv-utf8":
		var buf bytes.Buffer
		w := csv.NewWriter(&buf)
		w.WriteAll(recs)
		return buf.Bytes(), true
	case "csv-utf16":
		var sb strings.Builder
		for _, r := range recs {
			q := make([]string, len(r))
			for i, c := range r {
				q[i] = `"` + strings.ReplaceAll(c, `"`, `""`) + `"`
			}
			sb.WriteString(strings.Join(q, "\t"))
			sb.WriteString("\n")
		}
		u := utf16.Encode([]rune(sb.String()))
		out := make([]byte, 0, 2+len(u)*2)
		out = append(out, 0xFF, 0xFE)
		for _, c := range u {
			out = append(out, byte(c), byte(c>>8))
		}
		return out, true
	}
	return nil, false
}

// baLocalExport answers a Batch export from stored rows.
// handled=false: not ours, forward to Ahrefs as usual (valid signature, rows not all stored).
// handled=true, csv=nil: it is ours but cannot be answered; msg says why.
func baLocalExport(query string, body []byte) (csvBytes []byte, handled bool, msg string) {
	if baStore == nil || !baMergeOn || os.Getenv("AHREFS_BATCH_EXPORT_LOCAL") == "0" {
		return nil, false, ""
	}
	q, _ := url.ParseQuery(query)
	mode := q.Get("mode")
	if mode != "csv-utf8" && mode != "csv-utf16" {
		return nil, false, ""
	}
	var req struct {
		SignedInput   string          `json:"signed_input"`
		HiddenColumns json.RawMessage `json:"hidden_columns"`
	}
	if json.Unmarshal(body, &req) != nil || req.SignedInput == "" {
		return nil, false, ""
	}
	var blob struct {
		Input struct {
			Targets []json.RawMessage `json:"targets"`
			Filter  json.RawMessage   `json:"filter"`
		} `json:"input"`
		SignatureInfo struct {
			Signature string `json:"signature"`
		} `json:"signatureInfo"`
	}
	if json.Unmarshal([]byte(req.SignedInput), &blob) != nil || len(blob.Input.Targets) == 0 {
		return nil, false, ""
	}
	ours := blob.SignatureInfo.Signature == baLocalSig
	hidden := strings.TrimSpace(string(req.HiddenColumns))
	if hidden != "" && hidden != "[]" && hidden != "null" {
		if ours {
			return nil, true, "hidden columns are not supported for this list yet"
		}
		return nil, false, "" // valid Ahrefs signature: let Ahrefs apply the column choice
	}
	filter := baFilterSuffix(blob.Input.Filter)
	recs := [][]string{baCSVHeader}
	now := time.Now().Unix()
	for i, raw := range blob.Input.Targets {
		var t baTargetT
		if json.Unmarshal(raw, &t) != nil || t.Mode != "subdomains" || t.Protocol != "both" {
			if ours {
				return nil, true, "unsupported target"
			}
			return nil, false, ""
		}
		k, _ := baKey(t, filter)
		rec, ok, _ := baStore.Get(filecache.KindURL, k)
		var pl map[string]json.RawMessage
		var exp int64
		if ok && json.Unmarshal(rec.Payload, &pl) == nil && len(pl["ba"]) > 0 {
			json.Unmarshal(pl["ba_exp"], &exp)
		} else {
			ok = false
		}
		if !ok || (exp != 0 && now >= exp) {
			if ours {
				return nil, true, "this list expired, run the batch again to export it"
			}
			return nil, false, "" // official signature is valid, ask Ahrefs
		}
		var row map[string]json.RawMessage
		json.Unmarshal(pl["ba"], &row)
		row["target"] = raw
		recs = append(recs, baCSVRecord(i+1, row))
	}
	out, _ := baEncodeCSV(mode, recs)
	return out, true, ""
}

// tmBatchExport: the whole Batch list as CSV, from what is already stored. Never calls Ahrefs and uses no
// export limit. body is the page's own /v4/baTable request (targets + filter).
func tmBatchExport(mode string, body []byte) ([]byte, string) {
	if mode != "csv-utf8" && mode != "csv-utf16" {
		return nil, "unsupported format"
	}
	var in struct {
		Targets []json.RawMessage `json:"targets"`
		Filter  json.RawMessage   `json:"filter"`
	}
	if json.Unmarshal(body, &in) != nil || len(in.Targets) == 0 {
		return nil, "run the batch again, then press Export"
	}
	filter := baFilterSuffix(in.Filter)
	// The stored answer of exactly this request (if any), then the per-target rows.
	answered := map[string]json.RawMessage{}
	if acInst != nil {
		req := &http.Request{Method: http.MethodPost, URL: &url.URL{Path: "/v4/baTable"}}
		if cls := acClassify(req); cls != "" {
			if b, _, hit := acInst.Get(cls, acMakeKey(req, body)); hit {
				if rows, _, ok := baRows(b); ok {
					for _, row := range rows {
						if k, _ := baRowKey(row, filter); k != "" {
							answered[k] = row
						}
					}
				}
			}
		}
	}
	recs := [][]string{baCSVHeader}
	for i, raw := range in.Targets {
		var t baTargetT
		if json.Unmarshal(raw, &t) != nil || t.Target == "" {
			return nil, "unsupported target"
		}
		k, _ := baKey(t, filter)
		data := answered[k]
		if data == nil && baStore != nil {
			if rec, ok, _ := baStore.Get(filecache.KindURL, k); ok {
				var pl map[string]json.RawMessage
				if json.Unmarshal(rec.Payload, &pl) == nil {
					data = pl["ba"]
				}
			}
		}
		var row map[string]json.RawMessage
		if data == nil || json.Unmarshal(data, &row) != nil {
			return nil, "this list is not saved yet; run the batch again, then press Export"
		}
		row["target"] = raw
		recs = append(recs, baCSVRecord(i+1, row))
	}
	out, _ := baEncodeCSV(mode, recs)
	return out, ""
}
