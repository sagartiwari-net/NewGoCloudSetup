package chatgpt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"panel-api/automation"
)

// personalOnly holds emails whose last login found no paid workspace, so Check does not log in on every run.
var personalOnly sync.Map

func onPersonalWorkspace(cookies []automation.Cookie) bool {
	for _, c := range cookies {
		if c.Name == "_account" {
			return strings.EqualFold(strings.TrimSpace(c.Value), "personal")
		}
	}
	return false
}

// wantsPaidWorkspace is true only for a free personal session. Plus and Pro also live on "personal" and must be kept.
func wantsPaidWorkspace(ctx context.Context, cookies []automation.Cookie) bool {
	email := loginEmailFrom(ctx)
	if email == "" || !onPersonalWorkspace(cookies) {
		return false
	}
	if _, known := personalOnly.Load(email); known {
		return false
	}
	return sessionPlan(ctx, cookies) == "free"
}

func sessionPlan(ctx context.Context, cookies []automation.Cookie) string {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, sessionURL, nil)
	if err != nil {
		return ""
	}
	agent := strings.TrimSpace(automation.UserAgent(ctx))
	if agent == "" {
		agent = defaultUserAgent
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", cookieHeader(cookieMap(cookies)))
	resp, err := (&http.Client{Timeout: httpWait}).Do(req)
	if err != nil {
		return ""
	}
	defer resp.Body.Close()
	var session struct {
		AccessToken string `json:"accessToken"`
	}
	if json.NewDecoder(resp.Body).Decode(&session) != nil {
		return ""
	}
	return planFromToken(session.AccessToken)
}

// planFromToken reads the plan claim from the access token; the session JSON itself does not carry it.
func planFromToken(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return ""
	}
	var claims struct {
		Auth struct {
			Plan string `json:"chatgpt_plan_type"`
		} `json:"https://api.openai.com/auth"`
	}
	if json.Unmarshal(raw, &claims) != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(claims.Auth.Plan))
}
