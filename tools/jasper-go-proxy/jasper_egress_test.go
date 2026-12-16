package main

import (
	"context"
	"net/http"
	"testing"
)

func TestProxyHostForLogHidesCredentials(t *testing.T) {
	got := proxyHostForLog("http://user:secret@203.0.113.10:8080")
	if got != "203.0.113.10:8080" {
		t.Fatalf("host = %q", got)
	}
	if proxyHostForLog("") != "none" {
		t.Fatal("empty proxy should log none")
	}
}

func TestEgressClientKeySeparatesAccountProxy(t *testing.T) {
	direct := egressClientKey(context.Background())
	proxied := egressClientKey(context.WithValue(context.Background(), proxyContextKey, "http://user:secret@203.0.113.10:8080"))
	if direct == proxied {
		t.Fatalf("direct and proxied egress share key %q", direct)
	}
	if proxied != "account:http://user:secret@203.0.113.10:8080" {
		t.Fatalf("proxied key = %q", proxied)
	}
}

func TestVercelChallengeHeader(t *testing.T) {
	resp := &http.Response{Header: make(http.Header)}
	resp.Header.Set("X-Vercel-Mitigated", "challenge")
	if !isVercelChallenge(resp) {
		t.Fatal("expected vercel challenge")
	}
	resp.Header.Set("X-Vercel-Mitigated", "")
	if isVercelChallenge(resp) {
		t.Fatal("empty header is not a challenge")
	}
}
