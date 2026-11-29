package main

import (
	"testing"
	"time"
)

func TestForceMySQLUTCLocation(t *testing.T) {
	cases := []struct {
		in, want string
	}{
		{
			"u:p@tcp(127.0.0.1:3306)/db?charset=utf8mb4&parseTime=true&loc=Local",
			"u:p@tcp(127.0.0.1:3306)/db?charset=utf8mb4&parseTime=true&loc=UTC",
		},
		{
			"u:p@tcp(127.0.0.1:3306)/db?parseTime=true&loc=Asia%2FKolkata",
			"u:p@tcp(127.0.0.1:3306)/db?parseTime=true&loc=UTC",
		},
		{
			"u:p@tcp(127.0.0.1:3306)/db?parseTime=true&loc=UTC",
			"u:p@tcp(127.0.0.1:3306)/db?parseTime=true&loc=UTC",
		},
		{
			"u:p@tcp(127.0.0.1:3306)/db",
			"u:p@tcp(127.0.0.1:3306)/db?loc=UTC",
		},
	}
	for _, c := range cases {
		got := forceMySQLUTCLocation(c.in)
		if got != c.want {
			t.Fatalf("forceMySQLUTCLocation(%q)=%q want %q", c.in, got, c.want)
		}
	}
}

func TestParseDBTimeUTC(t *testing.T) {
	got, err := parseDBTime("2026-11-29 17:48:00")
	if err != nil {
		t.Fatal(err)
	}
	if got.Location() != time.UTC {
		t.Fatalf("want UTC loc got %v", got.Location())
	}
	if got.Hour() != 17 || got.Minute() != 48 {
		t.Fatalf("got %v", got)
	}
}
