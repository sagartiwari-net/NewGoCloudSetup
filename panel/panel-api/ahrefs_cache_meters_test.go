package main

import "testing"

func TestAhrefsCacheMetersShowsEveryLimit(t *testing.T) {
	got := ahrefsCacheMeters([]any{map[string]any{"key": "credits", "used": 7, "limit": 30}},
		`{"credits":100,"exports":20,"per_min_limit":10}`)
	want := []struct {
		key         string
		used, limit int
	}{{"credits", 7, 30}, {"exports", 0, 20}, {"exports_daily", 0, -1}, {"per_min_limit", 0, 10}}
	if len(got) != len(want) {
		t.Fatal(got)
	}
	for i, w := range want {
		m := got[i].(map[string]any)
		if m["key"] != w.key || m["used"] != w.used || m["limit"] != w.limit {
			t.Fatalf("%d: %v", i, m)
		}
	}
}
