package main

import (
	"strings"
	"testing"
)

func TestWithReferrerMeta(t *testing.T) {
	got := withReferrerMeta(`<html><head><title>x</title></head><body></body></html>`)
	if !strings.HasPrefix(got, `<html><head><meta name="referrer" content="same-origin"><title>`) {
		t.Fatal(got)
	}
	if out := withReferrerMeta(`<html><body>x</body></html>`); !strings.Contains(out, `<meta name="referrer" content="same-origin"><body>`) {
		t.Fatal(out)
	}
}
