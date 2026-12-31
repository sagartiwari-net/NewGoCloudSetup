package main

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func listPage(t *testing.T, items string, rows ...string) ([]byte, []byte) {
	t.Helper()
	data := "1:\"x\"\n28:[\"$\",\"div\",null,{\"children\":[[\"$\",\"$L34\",null,{\"checks\":[" + items + "]}],false]}]\n"
	push := func(s string) string {
		b, _ := json.Marshal([]any{1, s})
		return `<script nonce="n">self.__next_f.push(` + string(b) + `)</script>`
	}
	table := `<h1>Check Results</h1><div class="mt-6 overflow-hidden rounded-2xl bg-white ring-1 ring-line"><div>search</div><div class="x"><table><tbody class="d">`
	for _, r := range rows {
		table += `<tr class="g"><td>` + r + `</td></tr>`
	}
	mid := len(data) / 2 // the site cuts its data at any point
	return []byte("<main>" + table + `</tbody></table></div></div></main>` + push(data[:mid]) + push(data[mid:])), []byte(data)
}

func item(id, name, at string) string {
	return `{"id":"` + id + `","name":"` + name + `","createdAt":"` + at + `","aiScore":10}`
}

func TestOnlyOwnRows(t *testing.T) {
	dir, _ := os.Getwd()
	defer func() { _ = os.Chdir(dir) }()
	if err := os.Chdir(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	a, b, c := ownerKey(1, "asha"), ownerKey(1, "bina"), ownerKey(1, "chitra")
	owners = map[string]owned{
		"paper-asha-1": {Owner: a, At: 1798600000, Kind: "check"},
		"paper-bina-1": {Owner: b, At: 1798600000, Kind: "check"},
	}
	items := item("paper-asha-1", "asha </b> essay", "2026-12-31T02:00:00.000Z") + "," + item("paper-bina-1", "bina thesis", "2026-12-31T01:00:00.000Z") + "," + item("paper-unknown", "owner draft", "2026-12-31T00:00:00.000Z")
	html, data := listPage(t, items, "asha essay", "bina thesis", "owner draft")
	for _, isHTML := range []bool{true, false} {
		in := data
		if isHTML {
			in = html
		}
		out, ok := onlyOwnRows(in, isHTML, a, "check")
		s := string(out)
		if !ok || !strings.Contains(s, "paper-asha-1") || strings.Contains(s, "bina") || strings.Contains(s, "owner draft") || strings.Contains(s, "unknown") {
			t.Errorf("html=%v ok=%v %s", isHTML, ok, s)
		}
		out, ok = onlyOwnRows(in, isHTML, c, "check")
		s = string(out)
		if !ok || !strings.Contains(s, emptyHead) || strings.Contains(s, "paper-") || strings.Contains(s, "<tbody") {
			t.Errorf("empty html=%v ok=%v %s", isHTML, ok, s)
		}
	}

	// Later the site no longer lists asha's old paper; bina's is gone because it is newer than the last one.
	owners["paper-bina-1"] = owned{Owner: b, At: 1798900000, Kind: "check", Row: owners["paper-bina-1"].Row}
	_, data = listPage(t, item("paper-unknown", "owner draft", "2026-12-31T05:00:00.000Z"))
	if out, ok := onlyOwnRows(data, false, a, "check"); !ok || !strings.Contains(string(out), "paper-asha-1") {
		t.Error("old paper lost")
	}
	if out, _ := onlyOwnRows(data, false, b, "check"); strings.Contains(string(out), "paper-bina-1") {
		t.Error("a deleted paper came back")
	}

	// Layouts not known here are refused.
	for _, page := range []string{
		"<table><tbody><tr><td>bina thesis</td></tr></tbody></table>",
		"<main>paper-bina-1</main>",
		strings.Replace(string(html), "<tbody", "<section", 1),
	} {
		if _, ok := onlyOwnRows([]byte(page), true, a, "check"); ok {
			t.Errorf("shown: %s", page)
		}
	}
	if _, ok := onlyOwnRows([]byte("<main>No humanizations yet</main>"), true, a, "humanize"); !ok {
		t.Error("the site's own empty page is fine")
	}
}
