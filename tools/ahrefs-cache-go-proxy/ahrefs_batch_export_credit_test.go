package main

import (
	"net/http"
	"net/url"
	"strings"
	"testing"
)

func TestBatchExportHit(t *testing.T) {
	mk := func(method, rawQuery string) *http.Request {
		return &http.Request{Method: method, URL: &url.URL{Path: tmFreeExportPath, RawQuery: rawQuery}, Header: http.Header{}}
	}
	hit, ok := tmBatchExportHit(mk("POST", "mode=csv-utf8&src=%2Fv4%2FbaTable"), []byte(`{"targets":[]}`))
	if !ok || hit.key != "exports" || !hit.isExport || hit.reset != 7 || !strings.Contains(strings.ToLower(hit.action), "batch") {
		t.Fatalf("batch export must use the export rows limit: %+v %v", hit, ok)
	}
	if _, ok := tmBatchExportHit(mk("POST", "mode=csv-utf8&src=%2Fv4%2FseRefdomains"), nil); ok {
		t.Fatal("other free exports must stay free")
	}
	if _, ok := tmBatchExportHit(mk("GET", "src=%2Fv4%2FbaTable"), nil); ok {
		t.Fatal("only the POST of the batch page is billed")
	}
	if got := ahrefsCSVRows([]byte("a,b\n1,2\n3,4\n")); got != 2 {
		t.Fatalf("rows = %d, want 2 (heading is not a row)", got)
	}
}
