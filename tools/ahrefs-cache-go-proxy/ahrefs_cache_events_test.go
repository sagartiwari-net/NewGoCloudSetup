package main

import (
	"net/http/httptest"
	"testing"
)

func TestCacheTarget(t *testing.T) {
	r := httptest.NewRequest("GET", `/v4/seGetMetrics?input=%7B%22params%22%3A%7B%22target%22%3A%22ahrefs.com%2F%22%7D%7D`, nil)
	if got := tmCacheTarget(r, nil); got != "ahrefs.com/" {
		t.Fatalf("got %q", got)
	}
	r = httptest.NewRequest("POST", `/v4/baTable`, nil)
	if got := tmCacheTarget(r, []byte(`{"targets":["a.com","b.com","c.com","d.com"]}`)); got != "a.com, b.com, +2 more" {
		t.Fatalf("got %q", got)
	}
}
