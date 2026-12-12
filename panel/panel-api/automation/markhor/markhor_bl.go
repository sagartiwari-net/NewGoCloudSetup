package markhor

import (
	"context"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/url"
	"panel-api/automation"
	"strings"
)

// markhorProveToolAccess checks that /__mh/b/c still issues a challenge for this
// portal session. It must NOT POST /__mh/b/e — Markhor allows only one successful
// enroll per login; Capture would steal the shot the pool proxy needs.
func markhorProveToolAccess(ctx context.Context, client *http.Client, toolOrigin string) error {
	toolOrigin = strings.TrimRight(strings.TrimSpace(toolOrigin), "/")
	if toolOrigin == "" || client == nil {
		return automation.ErrUpstream
	}
	chal, err := markhorBLChallenge(ctx, client, toolOrigin)
	if err != nil {
		return err
	}
	if strings.TrimSpace(chal) == "" {
		return automation.At(automation.ErrLoginPage, toolOrigin+"/__mh/b/c")
	}
	log.Printf("[automation] markhor mh_bp challenge ok site=%s", markhorSiteCode(toolOrigin))
	return nil
}

func markhorSiteCode(toolOrigin string) string {
	u, err := url.Parse(strings.TrimSpace(toolOrigin))
	if err != nil || u.Host == "" {
		return "sm01"
	}
	host := strings.ToLower(u.Hostname())
	if i := strings.Index(host, "."); i > 0 {
		return host[:i]
	}
	return host
}

func markhorBLChallenge(ctx context.Context, client *http.Client, toolOrigin string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, toolOrigin+"/__mh/b/c", nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", markhorUserAgent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Origin", toolOrigin)
	req.Header.Set("Referer", toolOrigin+"/")
	resp, err := client.Do(req)
	if err != nil {
		return "", markhorTransportErr(ctx, err)
	}
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	resp.Body.Close()
	var out struct {
		C   string `json:"c"`
		Off bool   `json:"off"`
	}
	if json.Unmarshal(raw, &out) != nil || strings.TrimSpace(out.C) == "" || out.Off {
		low := strings.ToLower(string(raw))
		if strings.Contains(low, `"out":1`) || strings.Contains(low, "signed_out") {
			return "", automation.At(automation.ErrLoginPage, toolOrigin+"/__mh/b/c")
		}
		return "", automation.At(automation.ErrUpstream, toolOrigin+"/__mh/b/c")
	}
	return out.C, nil
}
