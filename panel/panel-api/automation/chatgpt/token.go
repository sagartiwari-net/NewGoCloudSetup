package chatgpt

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
)

const reasonTokenRevoked = "logged_out_token_revoked"

// tokenRevoked asks ChatGPT itself whether the access token still works. After a revoke the session page keeps
// returning the user and the token, so that page alone says "logged in" while the app shows the login screen.
// Only a clear answer counts; an outage or a Cloudflare page never does.
func tokenRevoked(ctx context.Context, client *http.Client, agent, cookie string, session []byte) bool {
	var payload struct {
		AccessToken string `json:"accessToken"`
	}
	if json.Unmarshal(session, &payload) != nil || payload.AccessToken == "" {
		return false
	}
	target, err := url.Parse(sessionURL)
	if err != nil {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.Scheme+"://"+target.Host+"/backend-api/me", nil)
	if err != nil {
		return false
	}
	req.Header.Set("User-Agent", agent)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Referer", homeURL)
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Authorization", "Bearer "+payload.AccessToken)
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	return resp.StatusCode == http.StatusUnauthorized && revokedTokenBody(body)
}

func revokedTokenBody(body []byte) bool {
	var reply struct {
		Error struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &reply) != nil {
		return false
	}
	switch reply.Error.Code {
	case "token_revoked", "token_invalidated", "token_expired":
		return true
	}
	return false
}
