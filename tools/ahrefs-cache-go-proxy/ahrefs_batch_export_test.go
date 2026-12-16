package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBatchOwnExport(t *testing.T) {
	baTestStore(t)
	row := json.RawMessage(baTestRow)
	k, sh := baRowKey(row, "")
	baSaveRow(k, sh, row, nil)
	call := func(body string) ([]byte, string) {
		return tmFreeExport(httptest.NewRequest(http.MethodPost, "/tm-free-csv?mode=csv-utf8&src=%2Fv4%2FbaTable", strings.NewReader(body)))
	}
	one := `{"target":"canva.com/","mode":"subdomains","protocol":"both"}`
	out, msg := call(`{"targets":[` + one + `],"filter":{"volumeMode":"monthly"}}`)
	if msg != "" || !strings.Contains(string(out), "1,canva.com/,subdomains,") {
		t.Fatalf("export: %q %s", msg, out)
	}
	if _, msg = call(`{"targets":[` + one + `,{"target":"new.com/","mode":"subdomains","protocol":"both"}]}`); msg == "" {
		t.Fatal("a list with an unsaved target must not give a part file")
	}
}
