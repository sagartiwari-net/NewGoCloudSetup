package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

const (
	tokenLiveFor    = time.Minute
	tokenRevokedFor = 30 * time.Minute
)

type tokenVerdict struct {
	revoked bool
	until   time.Time
}

var (
	tokenVerdicts   sync.Map // sha256 of the access token -> tokenVerdict
	tokenCheckURL   = "https://chatgpt.com/backend-api/me"
	tokenHTTPClient = func(req *http.Request) (*http.Response, error) { return httpClient.Do(req) }
)

// accessTokenRevoked asks ChatGPT whether the session's access token still works. After a revoke the session page
// keeps returning the user and the token, so it alone cannot tell. The answer is kept for a while because the
// session is probed on every request. An outage or a Cloudflare page never counts as revoked.
func accessTokenRevoked(ctx context.Context, session []byte, cookie, userAgent string) bool {
	var payload struct {
		AccessToken string `json:"accessToken"`
	}
	if json.Unmarshal(session, &payload) != nil || payload.AccessToken == "" {
		return false
	}
	key, now := sha256.Sum256([]byte(payload.AccessToken)), time.Now()
	if v, ok := tokenVerdicts.Load(key); ok && now.Before(v.(tokenVerdict).until) {
		return v.(tokenVerdict).revoked
	}
	tokenVerdicts.Range(func(k, v any) bool {
		if now.After(v.(tokenVerdict).until) {
			tokenVerdicts.Delete(k)
		}
		return true
	})
	// Parallel requests use this answer instead of asking again.
	tokenVerdicts.Store(key, tokenVerdict{until: now.Add(tokenLiveFor)})
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tokenCheckURL, nil)
	if err != nil {
		return false
	}
	if userAgent != "" {
		req.Header.Set("User-Agent", userAgent)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Cookie", cookie)
	req.Header.Set("Authorization", "Bearer "+payload.AccessToken)
	resp, err := tokenHTTPClient(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusUnauthorized || !revokedTokenBody(body) {
		return false
	}
	tokenVerdicts.Store(key, tokenVerdict{revoked: true, until: now.Add(tokenRevokedFor)})
	return true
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
