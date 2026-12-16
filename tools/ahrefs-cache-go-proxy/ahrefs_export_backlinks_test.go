package main

import (
	"encoding/csv"
	"net/url"
	"os"
	"strings"
	"testing"
)

// 47 rows of the Backlinks report (one link per domain) against the official CSV of the same rows.
// Data moves between the page call and the export call, so the fixture pairs rows by URL and the
// official file keeps only the cells that were identical in both captures.
func TestBacklinksCSVMatchesOfficial(t *testing.T) {
	rows, _ := os.ReadFile("testdata/bl_rows_47.json")
	body := []byte(`["Ok",{"data":{"rows":` + string(rows) + `}}]`)
	want, _ := os.ReadFile("testdata/bl_official_47.csv")
	input, _ := os.ReadFile("testdata/bl_input.json")
	q := url.Values{"src": {"/v4/seBacklinks?input=" + url.QueryEscape(string(input))}}
	got, ok := blCSV("csv-utf8", body, q)
	if !ok {
		t.Fatal("conversion refused")
	}
	g, _ := csv.NewReader(strings.NewReader(string(got))).ReadAll()
	w, _ := csv.NewReader(strings.NewReader(string(want))).ReadAll()
	if len(g) != len(w) {
		t.Fatalf("rows %d vs %d", len(g), len(w))
	}
	bad := 0
	for i := range w {
		for j := range w[i] {
			// Group counts of huge domains (here 142k vs 381k for aslain.com) change between two calls.
			if w[0][j] == "Links in group" && len(w[i][j]) >= 6 {
				continue
			}
			if g[i][j] != w[i][j] {
				bad++
				if bad < 15 {
					t.Errorf("row %d col %q: got %q want %q", i, w[0][j], g[i][j], w[i][j])
				}
			}
		}
	}
	if bad > 0 {
		t.Fatalf("%d cell differences", bad)
	}
}
