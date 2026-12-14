package main

import "testing"

func TestHeliumUpstreamNeedsCookie(t *testing.T) {
	cases := map[string]bool{
		"members.helium10.com": true,
		"app.helium10.com":     true,
		"h10api.pacvue.com":    true,
		"cdn.pacvue.com":       true,
		"example.com":          false,
		"":                     false,
	}
	for host, want := range cases {
		if got := heliumUpstreamNeedsCookie(host); got != want {
			t.Fatalf("heliumUpstreamNeedsCookie(%q)=%v want %v", host, got, want)
		}
	}
}

func TestParseCookieFromDBDedupesHeliumAuth(t *testing.T) {
	raw := `[
  {"domain":".members.helium10.com","hostOnly":false,"name":"sid","value":"dot-sid","expirationDate":1},
  {"domain":"members.helium10.com","hostOnly":true,"name":"sid","value":"host-sid","expirationDate":2},
  {"domain":".members.helium10.com","hostOnly":false,"name":"_identity","value":"dot-id","expirationDate":1},
  {"domain":"members.helium10.com","hostOnly":true,"name":"_identity","value":"host-id","expirationDate":2},
  {"domain":".helium10.com","hostOnly":false,"name":"_ga","value":"ga1"}
]`
	got := parseCookieFromDB(raw)
	if !containsCookie(got, "sid=host-sid") {
		t.Fatalf("expected host-only sid, got %q", got)
	}
	if containsCookie(got, "sid=dot-sid") {
		t.Fatalf("duplicate sid still present: %q", got)
	}
	if !containsCookie(got, "_identity=host-id") {
		t.Fatalf("expected host-only _identity, got %q", got)
	}
	if containsCookie(got, "_identity=dot-id") {
		t.Fatalf("duplicate _identity still present: %q", got)
	}
	if !containsCookie(got, "_ga=ga1") {
		t.Fatalf("expected analytics cookie kept, got %q", got)
	}
}

func containsCookie(header, pair string) bool {
	for _, p := range splitCookieHeader(header) {
		if p == pair {
			return true
		}
	}
	return false
}

func splitCookieHeader(header string) []string {
	parts := []string{}
	start := 0
	for i := 0; i <= len(header); i++ {
		if i == len(header) || header[i] == ';' {
			p := header[start:i]
			for len(p) > 0 && (p[0] == ' ' || p[0] == '\t') {
				p = p[1:]
			}
			if p != "" {
				parts = append(parts, p)
			}
			start = i + 1
		}
	}
	return parts
}
