package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPageOpensOnTheWorkingAccount(t *testing.T) {
	tokenAsks, alive := 0, true
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == helium10TokenPath {
			tokenAsks++
			id := r.URL.Query().Get("accountId")
			w.Header().Set("Content-Type", "application/json")
			if !alive || (id != "" && id != "1543181096" && id != "777") {
				w.WriteHeader(http.StatusForbidden)
				_, _ = w.Write([]byte(`{"name":"Access Denied"}`))
				return
			}
			_, _ = w.Write([]byte(`{"data":{"token":"secret","user":{"id":9},"account":{"id":1543181096}}}`))
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<html><head></head><body>Black Box</body></html>`))
	}))
	defer upstream.Close()

	open := func(accountID int, uri, dest string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "http://amzchelium.upays.in"+uri, nil)
		req.Header.Set("Accept", "text/html")
		req.Header.Set("Sec-Fetch-Dest", dest)
		if dest == "document" {
			req.Header.Set("Sec-Fetch-Mode", "navigate")
		}
		rr := httptest.NewRecorder()
		proxyUpstream(rr, req, Config{TargetURL: upstream.URL, HomePath: "/black-box/products"}, ToolAccount{ID: accountID, Cookie: "PHPSESSID=saved"})
		return rr
	}
	for uri, want := range map[string]string{
		"/black-box/products":                          "/black-box/products?accountId=1543181096",
		"/black-box/products?accountId=1543837027&x=1": "/black-box/products?accountId=1543181096&x=1",
		"/black-box/products?accountId=1543181096":     "",
		"/black-box/products?accountId=777":            "",
	} {
		rr := open(9001, uri, "document")
		if got := rr.Header().Get("Location"); got != want {
			t.Fatalf("%s went to %q, want %q", uri, got, want)
		}
		if want == "" && !strings.Contains(rr.Body.String(), "Black Box") {
			t.Fatalf("%s did not open", uri)
		}
	}
	// One ask without an id, and one for each other id in a link.
	if tokenAsks != 3 {
		t.Fatalf("asked for a token %d times", tokenAsks)
	}
	if rr := open(9001, "/api/v1/customers/me", "empty"); rr.Header().Get("Location") != "" {
		t.Fatal("a data request must not be redirected")
	}
	alive = false
	if rr := open(9002, "/black-box/products", "document"); rr.Header().Get("Location") != "" || !strings.Contains(rr.Body.String(), "Black Box") {
		t.Fatal("without a working account the page must open as before")
	}
}
