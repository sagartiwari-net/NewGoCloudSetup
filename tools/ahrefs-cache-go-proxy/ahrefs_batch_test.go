package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	filecache "ahrefs-proxy/barstore"
)

const baTestRow = `{"target":{"target":"canva.com/","mode":"subdomains","protocol":"both"},"tkLinkContextInput":{"signatureInfo":{"notAfter":"2099-01-01T00:00:00Z","signature":"x"}},"dr":["Some",93.0],"ar":["Some",141],"ur":["Some",44.0],"org_keywords":["Some","2151292"],"org_traffic":["Some",226835231],"org_value":["Some",7410247308],"backlinks":["Some","52482701"],"refdomains":["Some","460600"],"paid_keywords":"None"}`

func baTestStore(t *testing.T) {
	st, err := filecache.Open(filecache.Config{Dir: t.TempDir(), URLCapGB: 1, KWCapGB: 1, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	baStore = st
	t.Cleanup(func() { st.Close(); baStore = nil })
}

func TestBatchRowFeedsBarRecord(t *testing.T) {
	baTestStore(t)
	row := baTestRow
	k, sh := baRowKey(json.RawMessage(row), "")
	baSaveRow(k, sh, json.RawMessage(row), nil)
	body, ok, err := baStore.(*filecache.Store).GetAhrefsBody(filecache.KindURL, "canva.com")
	if err != nil || !ok {
		t.Fatalf("bar read failed: %v %v", ok, err)
	}
	var out []any
	json.Unmarshal(body, &out)
	root := out[1].(map[string]any)["root_domain"].(map[string]any)["stats"].(map[string]any)
	if root["domain_rating"].(float64) != 93 || root["backlinks"].(float64) != 52482701 || root["traffic"].(float64) != 226835231 {
		t.Fatalf("bar fields wrong: %v", root)
	}
}

func TestDomainModeRowNeverFeedsBar(t *testing.T) {
	baTestStore(t)
	row := strings.Replace(baTestRow, `"mode":"subdomains"`, `"mode":"domain"`, 1)
	k, sh := baRowKey(json.RawMessage(row), "")
	baSaveRow(k, sh, json.RawMessage(row), nil)
	if _, ok, _ := baStore.(*filecache.Store).GetAhrefsBody(filecache.KindURL, "canva.com"); ok {
		t.Fatal(`mode "domain" is a different level than the Bar root_domain; it must not write Bar fields`)
	}
}

func TestFilterSpacingIsIrrelevant(t *testing.T) {
	if baFilterSuffix(json.RawMessage(`{"volumeMode": "monthly"}`)) != "" || baFilterSuffix(nil) != "" {
		t.Fatal("default filter must be recognised whatever the spacing")
	}
	if baFilterSuffix(json.RawMessage(`{"volumeMode":"annual"}`)) == "" {
		t.Fatal("non-default filter must get its own key")
	}
}

func TestBatchPlanOrderRemoveAddReplace(t *testing.T) {
	baTestStore(t)
	baMergeOn = true
	defer func() { baMergeOn = false }()
	mk := func(d string) string {
		return `{"target":{"target":"` + d + `/","mode":"subdomains","protocol":"both"},"dr":["Some",1.0]}`
	}
	for _, d := range []string{"a.com", "b.com", "c.com"} {
		k, sh := baRowKey(json.RawMessage(mk(d)), "")
		baSaveRow(k, sh, json.RawMessage(mk(d)), json.RawMessage(`"S0"`))
	}
	req := func(ds ...string) []byte {
		s := `{"targets":[`
		for i, d := range ds {
			if i > 0 {
				s += ","
			}
			s += `{"target":"` + d + `/","mode":"subdomains","protocol":"both"}`
		}
		return []byte(s + `],"filter":{"volumeMode":"monthly"}}`)
	}
	p := baMakePlan(req("c.com", "a.com", "new.com", "b.com"), true)
	if len(p.cached) != 3 || len(p.missing) != 1 || p.missing[0] != 2 {
		t.Fatalf("plan wrong: cached=%d missing=%v", len(p.cached), p.missing)
	}
	var sub struct{ Targets []baTargetT }
	json.Unmarshal(p.subsetBody(), &sub)
	if len(sub.Targets) != 1 || sub.Targets[0].Target != "new.com/" {
		t.Fatalf("subset wrong: %+v", sub)
	}
	off := `["Ok",{"rows":[` + mk("new.com") + `],"signed_input":"S"}]`
	out, ok := p.mergeResponse([]byte(off))
	if !ok {
		t.Fatal("merge failed")
	}
	rows, _, _ := baRows(out)
	want := []string{"ba|subdomains|both||c.com", "ba|subdomains|both||a.com", "ba|subdomains|both||new.com", "ba|subdomains|both||b.com"}
	for i, r := range rows {
		if k, _ := baRowKey(r, ""); k != want[i] {
			t.Fatalf("row %d = %s want %s", i, k, want[i])
		}
	}
	// replaced/removed list is fully served from rows, and still carries a signed_input so the page renders
	q := baMakePlan(req("b.com", "new.com"), true)
	if len(q.missing) != 0 {
		t.Fatalf("new.com should now be cached")
	}
	full, ok := q.assemble(nil)
	if !ok {
		t.Fatal("full assemble failed")
	}
	if _, obj, _ := baRows(full); len(obj["signed_input"]) == 0 {
		t.Fatal("fully cached answer must still carry signed_input")
	}
	// a non-default filter never mixes with default-filter rows
	r2 := []byte(`{"targets":[{"target":"a.com/","mode":"subdomains","protocol":"both"}],"filter":{"volumeMode":"annual"}}`)
	if q := baMakePlan(r2, true); len(q.missing) != 1 {
		t.Fatal("different filter must not reuse rows")
	}
}

func TestLocalExportMatchesOfficialCSV(t *testing.T) {
	baTestStore(t)
	baMergeOn = true
	defer func() { baMergeOn = false }()
	raw, err := os.ReadFile("testdata/ba_rows_2.json")
	if err != nil {
		t.Fatal(err)
	}
	var rows []json.RawMessage
	json.Unmarshal(raw, &rows)
	var targets []json.RawMessage
	for _, r := range rows {
		k, sh := baRowKey(r, "")
		baSaveRow(k, sh, r, nil)
		var w struct{ Target json.RawMessage }
		json.Unmarshal(r, &w)
		targets = append(targets, w.Target)
	}
	blob := baLocalBlob(targets, json.RawMessage(`{"volumeMode":"monthly"}`))
	var blobStr string
	json.Unmarshal(blob, &blobStr)
	body, _ := json.Marshal(map[string]any{"signed_input": blobStr, "hidden_columns": []string{}})
	for mode, file := range map[string]string{"csv-utf8": "testdata/ba_official_utf8.csv", "csv-utf16": "testdata/ba_official_utf16.csv"} {
		want, _ := os.ReadFile(file)
		got, handled, msg := baLocalExport("mode="+mode, body)
		if !handled || got == nil {
			t.Fatalf("%s: not handled: %s", mode, msg)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s differs from official CSV:\n got  %q\n want %q", mode, got, want)
		}
	}
}
