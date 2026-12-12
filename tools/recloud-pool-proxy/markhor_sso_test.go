package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMarkhorWarmLive(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	// login via raw form
	client := &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(req *http.Request, via []*http.Request) error { return nil }}
	resp, err := client.Get("https://markhorseotool.com/login")
	if err != nil { t.Fatal(err) }
	b, _ := io.ReadAll(resp.Body); resp.Body.Close()
	html := string(b)
	csrf := ""
	if i := strings.Index(html, `name="csrf_token"`); i >= 0 {
		// crude
		j := strings.Index(html[i:], `value="`)
		if j >= 0 {
			rest := html[i+j+7:]
			csrf = rest[:strings.Index(rest, `"`)]
		}
	}
	form := "csrf_token=" + csrf + "&username=gebilalge73&password=gebilalge73"
	req, _ := http.NewRequest("POST", "https://markhorseotool.com/login", strings.NewReader(form))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	for _, c := range resp.Cookies() {
		req.AddCookie(c)
	}
	resp2, err := client.Do(req)
	if err != nil { t.Fatal(err) }
	io.Copy(io.Discard, resp2.Body); resp2.Body.Close()
	jar := ""
	for _, c := range resp2.Cookies() {
		jar = mergeMarkhorCookieHeaders(jar, c.Name+"="+c.Value)
	}
	// also from jar of client - collect from login redirect cookies via DefaultClient jar-less
	// re-get member with PHPSESSID from set-cookie on first get
	fmt.Println("after login cookies from resp2", jar, "status", resp2.StatusCode, "url", resp2.Request.URL)

	// Use recipe-less: pull cookies from Set-Cookie on member with session from login response
	// Simpler: use panel DB cookie
}

func TestMarkhorWithPanelCookie(t *testing.T) {
	if os.Getenv("LIVE") == "" {
		t.Skip("set LIVE=1")
	}
	raw, err := os.ReadFile("../../panel/panel-api/data/panel.db")
	_ = raw; _ = err
	// read via sqlite in shell instead — pass COOKIE env
	cookie := os.Getenv("COOKIE")
	if cookie == "" {
		t.Fatal("COOKIE env required")
	}
	jar := parseCookieHeader(cookie)
	r, _ := http.NewRequest("GET", "http://127.0.0.1:8096/", nil)
	r.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36")
	ctx := context.Background()
	tool := "https://sm01.markhorseotool.com"
	jar = warmMarkhorPortalSSO(ctx, r, jar, tool)
	fmt.Println("after SSO has_mh_bp", markhorCookieHeaderHas(jar, "mh_bp"), "jar_names", names(jar))
	jar = warmMarkhorBrowserProof(ctx, r, jar, tool)
	fmt.Println("after proof has_mh_bp", markhorCookieHeaderHas(jar, "mh_bp"), "jar_names", names(jar))

	req, _ := http.NewRequest("GET", tool+"/analytics/overview/?searchType=domain&q=worldwildlife.org", nil)
	req.Header.Set("Cookie", jar)
	req.Header.Set("User-Agent", r.Header.Get("User-Agent"))
	req.Header.Set("Accept", "text/html")
	req.Header.Set("Referer", tool+"/")
	resp, err := http.DefaultClient.Do(req)
	if err != nil { t.Fatal(err) }
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 50000)); resp.Body.Close()
	low := strings.ToLower(string(b))
	fmt.Println("status", resp.StatusCode, "len", len(b), "one", strings.Contains(low, "one moment"), "signed", strings.Contains(low, "signed out"), "json", strings.HasPrefix(strings.TrimSpace(string(b)), "{"))
	if len(b) < 200 {
		fmt.Println("body", string(b))
	}
	_ = json.Marshal
}

func names(jar string) string {
	out := []string{}
	for _, p := range strings.Split(jar, ";") {
		p = strings.TrimSpace(p)
		if i := strings.Index(p, "="); i > 0 {
			out = append(out, p[:i])
		}
	}
	return strings.Join(out, ",")
}
