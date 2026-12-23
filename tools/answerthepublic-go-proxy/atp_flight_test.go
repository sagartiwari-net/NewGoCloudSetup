package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func pushScript(s string) string {
	b, _ := json.Marshal(s)
	return "<script>self.__next_f.push([1," + string(b) + "])</script>"
}

func joinFlight(t *testing.T, page []byte) string {
	t.Helper()
	var all string
	for _, m := range atpFlightPushRe.FindAllSubmatch(page, -1) {
		var part []any
		if err := json.Unmarshal(m[1], &part); err != nil {
			t.Fatal(err)
		}
		all += part[1].(string)
	}
	return all
}

func TestRewriteATPPageKeepsTextRowLengths(t *testing.T) {
	swap := func(b []byte) []byte {
		return bytes.ReplaceAll(b, []byte("https://old.test"), []byte("https://a-much-longer-host.test/x"))
	}
	text := "é </script> load('https://old.test/gtm.js')\nnext: line"
	flight := fmt.Sprintf(":HL[\"https://old.test/a.css\"]\n5b:T%x,%s5c:[\"$\",\"https://old.test/b\"]\n", len(text), text)
	cut := strings.Index(flight, "gtm.js") // the text row spans two scripts
	page := `<a href="https://old.test/c">x</a>` + pushScript(flight[:cut]) + pushScript(flight[cut:])

	got := rewriteATPPage([]byte(page), swap)
	want := string(swap([]byte(text)))
	wantFlight := fmt.Sprintf(":HL[\"https://a-much-longer-host.test/x/a.css\"]\n5b:T%x,%s5c:[\"$\",\"https://a-much-longer-host.test/x/b\"]\n", len(want), want)
	if joined := joinFlight(t, got); joined != wantFlight {
		t.Fatalf("flight:\n%q\nwant:\n%q", joined, wantFlight)
	}
	if bytes.Contains(got, []byte("https://old.test")) || bytes.Contains(got, []byte{0}) {
		t.Fatalf("page: %s", got)
	}
}

func TestRewriteATPPageLeavesUnknownDataAlone(t *testing.T) {
	swap := func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("old"), []byte("newer")) }
	bad := pushScript("5b:T999,old text that is too short")
	if got := string(rewriteATPPage([]byte("<p>old</p>"+bad), swap)); got != "<p>newer</p>"+bad {
		t.Fatalf("got %s", got)
	}
}
