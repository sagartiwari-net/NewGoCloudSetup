package main

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Temporary: finds out why one browser is refused its Helium token while another
// browser on the same account gets it. Remove once the cause is fixed.

const tokenProbePath = "/api/v1/site/token"

var (
	tokenProbeMu   sync.Mutex
	tokenProbeLast time.Time
	probeLongValue = regexp.MustCompile(`[A-Za-z0-9_.%+/=@-]{24,}`)
	probeSpaces    = regexp.MustCompile(`\s+`)
)

// probeTokenRefusal repeats a refused token request a few ways and logs only the
// statuses. It never logs cookie values, header values or a token.
func probeTokenRefusal(r *http.Request, acc ToolAccount, base *url.URL, origin string, body []byte) {
	if r.Method != http.MethodGet || r.URL.Path != tokenProbePath {
		return
	}
	tokenProbeMu.Lock()
	if time.Since(tokenProbeLast) < time.Minute {
		tokenProbeMu.Unlock()
		return
	}
	tokenProbeLast = time.Now()
	tokenProbeMu.Unlock()

	full := cookiesForUpstream(acc, r)
	saved := strings.TrimSpace(acc.Cookie)
	target := upstreamURL(base, r.URL.RequestURI())
	all := http.Header{}
	src := r.Clone(context.Background())
	tmp := &http.Request{Header: all}
	copyRequestHeaders(tmp, src)
	if ref := r.Referer(); ref != "" {
		all.Set("Referer", string(rewriteOutbound([]byte(ref), base.Scheme+"://"+base.Host, origin)))
	}
	noIP := all.Clone()
	for _, name := range []string{"X-Forwarded-For", "X-Real-Ip", "X-Forwarded-Proto", "X-Forwarded-Port"} {
		noIP.Del(name)
	}
	noAuth := all.Clone()
	noAuth.Del("Authorization")
	noAuth.Del("X-Pacvue-Token")
	bareReq := &http.Request{Header: http.Header{}}
	setBareUpstreamHeaders(bareReq, r)

	snippet := probeSpaces.ReplaceAllString(string(body), " ")
	snippet = probeLongValue.ReplaceAllString(snippet, "…")
	if len(snippet) > 200 {
		snippet = snippet[:200]
	}
	log.Printf("[PROBE] host=%s ua=%q reply=%q", r.Host, r.UserAgent(), snippet)
	log.Printf("[PROBE] headers=%s", strings.Join(headerNames(all), ","))
	log.Printf("[PROBE] cookies only in browser=%s", strings.Join(extraCookieNames(browserCookiesForUpstream(r), saved), ","))
	log.Printf("[PROBE] cookies only in memory=%s", strings.Join(extraCookieNames(full, saved+"; "+browserCookiesForUpstream(r)), ","))

	go func() {
		for _, c := range []struct {
			name   string
			header http.Header
			cookie string
		}{
			{"same again", all, full},
			{"saved cookie only", all, saved},
			{"without login headers", noAuth, full},
			{"without ip headers", noIP, full},
			{"basic headers", bareReq.Header, full},
			{"basic headers + saved cookie only", bareReq.Header, saved},
		} {
			log.Printf("[PROBE] %s -> %s", c.name, probeStatus(target, c.header, c.cookie))
			time.Sleep(500 * time.Millisecond)
		}
	}()
}

func probeStatus(target string, header http.Header, cookie string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return "error"
	}
	req.Header = header.Clone()
	req.Header.Set("Cookie", cookie)
	resp, err := upstreamClient.Do(req)
	if err != nil {
		return "error"
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.Status
}

func headerNames(h http.Header) []string {
	names := make([]string, 0, len(h))
	for name := range h {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func extraCookieNames(header, known string) []string {
	order, _ := parseCookieHeader(header)
	_, have := parseCookieHeader(known)
	var out []string
	for _, name := range order {
		if _, ok := have[name]; !ok {
			out = append(out, name)
		}
	}
	return out
}
