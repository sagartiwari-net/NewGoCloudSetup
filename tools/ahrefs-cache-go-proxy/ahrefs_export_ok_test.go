package main

import (
	"os"
	"strings"
	"testing"
)

func TestOrganicKeywordsCSVMatchesOfficial(t *testing.T) {
	body, _ := os.ReadFile("testdata/ok_rows_5.json")
	want, _ := os.ReadFile("testdata/ok_official_5.csv")
	got, ok := okKeywordsCSV("csv-utf8", body)
	if !ok {
		t.Fatal("conversion refused")
	}
	if string(got) != string(want) {
		t.Fatalf("mismatch\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestOrganicKeywordsCSVMatchesOfficial12(t *testing.T) {
	body, _ := os.ReadFile("testdata/ok_rows_12.json")
	want, _ := os.ReadFile("testdata/ok_official_12.csv")
	got, ok := okKeywordsCSV("csv-utf8", body)
	if !ok {
		t.Fatal("conversion refused")
	}
	if string(got) != string(want) {
		t.Fatalf("mismatch\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestOrganicKeywordsCSVMatchesOfficialNew(t *testing.T) {
	body, _ := os.ReadFile("testdata/ok_rows_14new.json")
	want, _ := os.ReadFile("testdata/ok_official_14new.csv")
	got, ok := okKeywordsCSV("csv-utf8", body)
	if !ok {
		t.Fatal("conversion refused")
	}
	if string(got) != string(want) {
		t.Fatalf("mismatch\n got:\n%s\nwant:\n%s", got, want)
	}
}

func TestOrganicKeywordsCSVMatchesOfficial9(t *testing.T) {
	body, _ := os.ReadFile("testdata/ok_rows_9.json")
	want, _ := os.ReadFile("testdata/ok_official_9.csv")
	got, ok := okKeywordsCSV("csv-utf8", body)
	if !ok {
		t.Fatal("conversion refused")
	}
	if string(got) != string(want) {
		t.Fatalf("mismatch\n got:\n%s\nwant:\n%s", got, want)
	}
}

// Anything not verified against an official export must make the converter refuse.
func TestOrganicKeywordsCSVRefusesUnverified(t *testing.T) {
	body, _ := os.ReadFile("testdata/ok_rows_5.json")
	for _, patch := range []struct{ from, to string }{
		{`"US"`, `"MK"`},
		{`"ai_overview"`, `"shopping_ads"`},
		{`["en"]`, `["pl"]`},
	} {
		b := []byte(strings.Replace(string(body), patch.from, patch.to, 1))
		if string(b) == string(body) {
			continue
		}
		if _, ok := okKeywordsCSV("csv-utf8", b); ok {
			t.Fatalf("expected refusal for %s -> %s", patch.from, patch.to)
		}
	}
}
