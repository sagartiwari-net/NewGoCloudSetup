package main

import (
	"strings"
	"testing"
)

func TestSameViewSettings(t *testing.T) {
	a := `{"settings":{"overviewHighlightChanges":"Last2Years","topPagesCompare":"prevYear","trafficMovedNoticeClosed":true},"limits":{"n":12345678901234567}}`
	b := `{"settings":{"overviewHighlightChanges":["Date",1791504000.0],"trafficMovedNoticeClosed":true},"limits":{"n":12345678901234567}}`
	x, ok1 := tmSameViewSettings([]byte(a))
	y, ok2 := tmSameViewSettings([]byte(b))
	if !ok1 || !ok2 || string(x) != string(y) {
		t.Fatalf("two accounts must get the same settings:\n%s\n%s", x, y)
	}
	for _, want := range []string{`"overviewHighlightChanges":"Last7Days"`, `"trafficMovedNoticeClosed":true`, `12345678901234567`} {
		if !strings.Contains(string(x), want) {
			t.Fatalf("missing %s in %s", want, x)
		}
	}
	if w, ok := tmSameViewSettings([]byte(`["Ok",{"settings":{}}]`)); !ok || !strings.HasPrefix(string(w), `["Ok",{`) {
		t.Fatalf("wrapped answer: %v %s", ok, w)
	}
	for _, other := range []string{`["Error","x"]`, `<html>`, `{"limits":1}`} {
		if out, ok := tmSameViewSettings([]byte(other)); ok || string(out) != other {
			t.Fatalf("must not touch %s", other)
		}
	}
}
