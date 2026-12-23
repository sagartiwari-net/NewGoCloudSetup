package main

import (
	"strings"
	"testing"
)

func TestLoginWallNeedsNoLiveToken(t *testing.T) {
	pad := strings.Repeat("x", 900)
	live := []byte(pad + `"accessToken":"eyabc" "Log in or sign up"`)
	if hit, reason := chatGPTLogoutDetected("/", live, Config{}); hit {
		t.Fatalf("live page treated as logged out: %s", reason)
	}
	dead := []byte(pad + `"accessToken" Log in or sign up`)
	if hit, _ := chatGPTLogoutDetected("/", dead, Config{}); !hit {
		t.Fatal("login page not detected")
	}
}

func TestWatchScriptIgnoresItsOwnText(t *testing.T) {
	js := panelLoginWallWatchScript()
	if strings.Contains(js, "document.body.textContent") {
		t.Fatal("watch script reads textContent, which contains its own strings")
	}
	if strings.Index(js, "/api/auth/session") > strings.Index(js, "/api/rotate-session") {
		t.Fatal("session must be checked before rotating")
	}
}
