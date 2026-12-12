package main

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// Run with: RCP_LIVE=1 go test -count=1 -run TestLiveSeoshope ./
// Optional: RCP_SR_GATE=... overrides the cookie value.
func TestLiveSeoshopeRewriteAndSproxy(t *testing.T) {
	if os.Getenv("RCP_LIVE") == "" {
		t.Skip("set RCP_LIVE=1 to hit semnew.accesstool.in")
	}
	gate := strings.TrimSpace(os.Getenv("RCP_SR_GATE"))
	if gate == "" {
		gate = "1797100546.4.350c6d1ba2329b1835c5b046023ded319d7b001a028e9f83aee5365aecb09b3e"
	}
	client := &http.Client{Timeout: 45 * time.Second}
	ua := "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36"
	cookie := "sr_gate=" + gate

	req, _ := http.NewRequest(http.MethodGet, "https://semnew.accesstool.in/analytics/overview/?searchType=domain&q=noxtools.com", nil)
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Referer", "https://semnew.accesstool.in/")
	resp, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatalf("overview status %d", resp.StatusCode)
	}
	html := string(raw)
	if !strings.Contains(html, "__sm2mfp") {
		t.Fatal("overview missing __sm2mfp — cookie may be dead")
	}

	out := rewriteUpstreamText(html, "https://semnew.accesstool.in", "semnew.accesstool.in", "https://smrsrcp.upays.in", "smrsrcp.upays.in")
	out = injectCDNRewriteHead(out, "/__sproxy__", "/__cproxy__")
	if strings.Contains(out, "accesstool.in") {
		idx := strings.Index(out, "accesstool.in")
		start := idx - 80
		if start < 0 {
			start = 0
		}
		end := idx + 80
		if end > len(out) {
			end = len(out)
		}
		t.Fatalf("rewritten HTML still has accesstool.in near: %s", out[start:end])
	}
	if !strings.Contains(out, "https://smrsrcp.upays.in/__sproxy__/remote-integrations") {
		t.Fatal("expected rewritten __sm2mfp base")
	}
	if !strings.Contains(out, "data-tm-rcp-cdn") {
		t.Fatal("expected CDN rewrite head inject")
	}

	// Case-sensitive MF names — capital V1 is required.
	mfURL := "https://semnew.accesstool.in/__sproxy__/remote-integrations/search-bar-V1/mf-manifest.json"
	mfReq, _ := http.NewRequest(http.MethodGet, mfURL, nil)
	mfReq.Header.Set("User-Agent", ua)
	mfReq.Header.Set("Cookie", cookie)
	mfReq.Header.Set("Referer", "https://semnew.accesstool.in/analytics/overview/")
	mfReq.Header.Set("Origin", "https://semnew.accesstool.in")
	mfResp, err := client.Do(mfReq)
	if err != nil {
		t.Fatal(err)
	}
	mfBody, _ := io.ReadAll(io.LimitReader(mfResp.Body, 1<<20))
	mfResp.Body.Close()
	if mfResp.StatusCode != 200 {
		t.Fatalf("search-bar-V1 status %d body=%s", mfResp.StatusCode, truncate(string(mfBody), 200))
	}
	if !strings.Contains(string(mfBody), "search_bar") && !strings.Contains(string(mfBody), "remoteEntry") {
		t.Fatalf("unexpected manifest body: %s", truncate(string(mfBody), 200))
	}

	// Lowercase path must NOT be used by our rewrite helpers (document for regression).
	bad := "https://semnew.accesstool.in/__sproxy__/remote-integrations/search-bar-v1/mf-manifest.json"
	badReq, _ := http.NewRequest(http.MethodGet, bad, nil)
	badReq.Header.Set("User-Agent", ua)
	badReq.Header.Set("Cookie", cookie)
	badReq.Header.Set("Referer", "https://semnew.accesstool.in/")
	badResp, err := client.Do(badReq)
	if err != nil {
		t.Fatal(err)
	}
	badResp.Body.Close()
	if badResp.StatusCode == 200 {
		t.Fatal("unexpected: lowercase search-bar-v1 returned 200 — casing assumption changed")
	}
}

func TestLiveLocalProxyNoCrossOriginLeak(t *testing.T) {
	if os.Getenv("RCP_LIVE") == "" {
		t.Skip("set RCP_LIVE=1 to hit semnew.accesstool.in")
	}
	gate := strings.TrimSpace(os.Getenv("RCP_SR_GATE"))
	if gate == "" {
		gate = "1797100546.4.350c6d1ba2329b1835c5b046023ded319d7b001a028e9f83aee5365aecb09b3e"
	}
	slot := poolSlot{
		ID:          14,
		Label:       "Server 14",
		UpstreamURL: "https://semnew.accesstool.in",
		Cookie:      "sr_gate=" + gate,
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodOptions {
			setProxyCorsHeaders(w, r)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		resp, err := forwardToSlot(r, nil, slot)
		if err != nil {
			http.Error(w, err.Error(), 502)
			return
		}
		defer resp.Body.Close()
		for k, vals := range resp.Header {
			lk := strings.ToLower(k)
			if lk == "set-cookie" || lk == "content-length" || strings.HasPrefix(lk, "access-control-") {
				continue
			}
			for _, v := range vals {
				w.Header().Add(k, v)
			}
		}
		setProxyCorsHeaders(w, r)
		ct := strings.ToLower(resp.Header.Get("Content-Type"))
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
		if strings.Contains(ct, "text/html") || strings.Contains(ct, "javascript") || strings.Contains(ct, "json") {
			out := rewriteUpstreamText(string(raw), "https://semnew.accesstool.in", "semnew.accesstool.in", "http://"+r.Host, r.Host)
			if strings.Contains(ct, "text/html") {
				out = injectCDNRewriteHead(out, "/__sproxy__", "/__cproxy__")
			}
			w.WriteHeader(resp.StatusCode)
			_, _ = io.WriteString(w, out)
			return
		}
		w.WriteHeader(resp.StatusCode)
		_, _ = w.Write(raw)
	}))
	defer srv.Close()

	client := &http.Client{Timeout: 45 * time.Second}
	// Overview through local proxy must not mention accesstool.
	ov, err := client.Get(srv.URL + "/analytics/overview/?searchType=domain&q=noxtools.com")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(io.LimitReader(ov.Body, 4<<20))
	ov.Body.Close()
	if ov.StatusCode != 200 {
		t.Fatalf("local overview %d", ov.StatusCode)
	}
	html := string(body)
	if strings.Contains(html, "accesstool.in") {
		t.Fatalf("local proxy HTML still leaks accesstool.in")
	}
	if !strings.Contains(html, srv.URL+"/__sproxy__/remote-integrations") && !strings.Contains(html, "http://"+strings.TrimPrefix(srv.URL, "http://")+"/__sproxy__/remote-integrations") {
		// httptest URL host is 127.0.0.1:port
		if !strings.Contains(html, "/__sproxy__/remote-integrations") {
			t.Fatalf("expected same-origin __sproxy__ base in HTML")
		}
	}

	mf, err := client.Get(srv.URL + "/__sproxy__/remote-integrations/search-bar-V1/mf-manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	mfBody, _ := io.ReadAll(io.LimitReader(mf.Body, 1<<20))
	mf.Body.Close()
	if mf.StatusCode != 200 {
		t.Fatalf("local sproxy manifest %d: %s", mf.StatusCode, truncate(string(mfBody), 200))
	}
	acao := mf.Header.Get("Access-Control-Allow-Origin")
	if strings.Contains(acao, "accesstool.in") {
		t.Fatalf("leaked upstream CORS origin: %s", acao)
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
