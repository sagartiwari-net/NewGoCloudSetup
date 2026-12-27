package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestRewriteNextFlightTextKeepsLengths(t *testing.T) {
	rewrite := func(b []byte) []byte {
		return bytes.ReplaceAll(b, []byte("https://a.test"), []byte("https://longer.example.test"))
	}
	push := func(s string) string {
		b, _ := json.Marshal(s)
		return `<script>self.__next_f.push([1,` + string(b) + `])</script>`
	}
	// The text row is 23 bytes ("é" is two) and is split across two pushes.
	html := push("1:\"$Sx\"\n2:T17,<é> https:") + "<p>x</p>" + push("//a.test/abc3:[\"next\"]\n")
	got := string(rewriteNextFlightText([]byte(html), rewrite))

	var data string
	for _, m := range nextFlightPush.FindAllStringSubmatch(got, -1) {
		var part string
		if err := json.Unmarshal([]byte(m[1]), &part); err != nil {
			t.Fatal(err)
		}
		data += part
	}
	want := "1:\"$Sx\"\n2:T24,<é> https://longer.example.test/abc3:[\"next\"]\n"
	if data != want {
		t.Errorf("got %q, want %q", data, want)
	}
	if strings.Contains(got, "<é>") || !strings.Contains(got, "<p>x</p>") {
		t.Errorf("markup not preserved: %s", got)
	}

	broken := push("2:Tffff,short")
	if string(rewriteNextFlightText([]byte(broken), rewrite)) != broken {
		t.Error("malformed data must stay unchanged")
	}
}
