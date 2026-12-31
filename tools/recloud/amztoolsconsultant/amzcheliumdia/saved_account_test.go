package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestPageDropsAnotherAccountsSavedTokens(t *testing.T) {
	page := `<html><head><script data-helium-ls-bootstrap>try{if(window.localStorage.getItem("CURRENT_ACCOUNT_ID")!=="1543181096"){window.localStorage.setItem("CURRENT_ACCOUNT_ID","1543181096");}}catch(e){}</script></head><body>Black Box</body></html>`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(page))
	}))
	defer upstream.Close()

	req := httptest.NewRequest(http.MethodGet, "http://amzchelium.upays.in/black-box/products?accountId=1543837027", nil)
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Sec-Fetch-Dest", "document")
	req.Header.Set("Sec-Fetch-Mode", "navigate")
	rr := httptest.NewRecorder()
	proxyUpstream(rr, req, Config{TargetURL: upstream.URL}, ToolAccount{Cookie: "PHPSESSID=saved"})
	body := rr.Body.String()
	ours := strings.Index(body, `data-tm-h10-account`)
	if ours < 0 || !strings.Contains(body, `var id = "1543181096"`) {
		t.Fatal("the page does not drop an old account")
	}
	if ours > strings.Index(body, "data-helium-ls-bootstrap") {
		t.Fatal("the cleanup must run before the app scripts")
	}
	if got := dropOldAccountScript([]byte("<html><head></head></html>")); got != "" {
		t.Fatal("a page without an account must be left alone")
	}
}
