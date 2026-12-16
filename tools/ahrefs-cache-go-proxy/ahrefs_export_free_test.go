package main

import (
	"net/url"
	"strings"
	"testing"
	"unicode/utf16"
)

// Every registered converter must refuse (not panic, not emit a file) on input it does not recognise.
func TestFreeConvertersRefuseGarbage(t *testing.T) {
	bodies := [][]byte{nil, []byte(`null`), []byte(`[]`), []byte(`{}`), []byte(`["ok",{}]`), []byte(`["ok",{"rows":[[1,2,3]]}]`),
		[]byte(`["ok",{"rows":{"rows":[[1]]}}]`), []byte(`["ok",{"tableData":{"rows":[["a"]]}}]`), []byte(`not json`)}
	srcs := []string{"", "/v4/x", "/v4/x?input=", "/v4/x?input=%7B%7D", "/v4/x?input=%7B%22params%22%3A%7B%22shape%22%3A%5B%5D%7D%7D"}
	for path, fn := range tmFreeReports {
		for _, b := range bodies {
			for _, s := range srcs {
				for _, vol := range []string{"", "monthly", "average"} {
					q := url.Values{"src": {s}, "vol": {vol}, "titles": {"0"}, "hidden": {""}}
					if out, ok := fn("csv-utf8", b, q); ok || out != nil {
						t.Fatalf("%s accepted garbage (body %q src %q vol %q)", path, b, s, vol)
					}
					q.Set("_body", `{}`)
					if out, ok := fn("csv-utf8", b, q); ok || out != nil {
						t.Fatalf("%s accepted garbage POST (body %q src %q)", path, b, s)
					}
				}
			}
		}
	}
}

func TestFreeEncodeUTF16(t *testing.T) {
	out, ok := baEncodeCSV("csv-utf16", [][]string{{"a", `b"c`}, {"é", "日本"}})
	if !ok || len(out) < 2 || out[0] != 0xFF || out[1] != 0xFE {
		t.Fatal("missing UTF-16 LE BOM")
	}
	u := make([]uint16, 0, len(out)/2)
	for i := 2; i+1 < len(out); i += 2 {
		u = append(u, uint16(out[i])|uint16(out[i+1])<<8)
	}
	want := "\"a\"\t\"b\"\"c\"\n\"é\"\t\"日本\"\n"
	if got := string(utf16.Decode(u)); got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if strings.Contains(string(out), "\r") {
		t.Fatal("unexpected CR")
	}
}

func TestHiddenColumns(t *testing.T) {
	csvIn := []byte("A,B,C\n1,2,3\n")
	saved := tmHiddenCols
	defer func() { tmHiddenCols = saved }()
	tmHiddenCols = map[string]map[string][]string{"/v4/x": {"hb": {"B"}, "none": {}}, "/v4/y": {"*": {}}}
	got, ok := tmHiddenApply("/v4/x", "hb", csvIn)
	if !ok || len(got[0]) != 2 || got[0][0] != "A" || got[0][1] != "C" || got[1][1] != "3" {
		t.Fatalf("drop failed: %v %v", got, ok)
	}
	if got, ok = tmHiddenApply("/v4/x", "hb||none", csvIn); !ok || len(got[0]) != 2 {
		t.Fatalf("combo failed: %v", got)
	}
	if _, ok = tmHiddenApply("/v4/x", "unknown", csvIn); ok {
		t.Fatal("unknown id must refuse")
	}
	if got, ok = tmHiddenApply("/v4/y", "anything||else", csvIn); !ok || len(got[0]) != 3 {
		t.Fatalf("wildcard must keep every column: %v", got)
	}
}
