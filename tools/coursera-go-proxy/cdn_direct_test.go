package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

type tries func(*http.Request) (*http.Response, error)

func (f tries) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCDNFilesSkipTheAccountProxy(t *testing.T) {
	was := httpClient.Transport
	defer func() { httpClient.Transport = was }()
	var used []string
	direct := 200
	httpClient.Transport = tries(func(r *http.Request) (*http.Response, error) {
		px := upstreamProxyKey(r.Context())
		used = append(used, px)
		status := 200
		if px == "" {
			if direct == 0 {
				return nil, errors.New("no route")
			}
			status = direct
		}
		return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
	})
	run := func(method, url, cookie string) string {
		used = nil
		req, _ := http.NewRequestWithContext(context.WithValue(context.Background(), proxyContextKey, "px:1"), method, url, nil)
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		if resp, err := fetchUpstream(accountStateFor(9100, "a=1"), req, "a=1", "px:1"); err != nil || resp.StatusCode != 200 {
			t.Fatal(url, err)
		}
		return strings.Join(used, ">")
	}
	const video = "https://d3c33hcgiwev3.cloudfront.net/v/index.mp4"
	for name, c := range map[string][2]string{
		"video":     {run("GET", video, ""), ""},
		"account":   {run("GET", "https://www.coursera.org/api/x", "a=1"), "px:1"},
		"enroll":    {run("POST", "https://www.coursera.org/api/enroll", "a=1"), "px:1"},
		"upload":    {run("POST", "https://s3.amazonaws.com/x", ""), "px:1"},
		"lookalike": {run("GET", "https://evilcloudfront.net/x", ""), "px:1"},
	} {
		if c[0] != c[1] {
			t.Errorf("%s went through %q, want %q", name, c[0], c[1])
		}
	}
	for _, direct = range []int{403, 0} {
		if got := run("GET", video, ""); got != ">px:1" {
			t.Errorf("CDN answer %d: tried %q", direct, got)
		}
	}
	if httpClient.Timeout != 0 {
		t.Error("a client timeout cuts long videos")
	}
}
