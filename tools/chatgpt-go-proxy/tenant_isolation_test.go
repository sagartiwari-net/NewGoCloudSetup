package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestConversationCacheIsPerAccount(t *testing.T) {
	r := httptest.NewRequest(http.MethodGet, "/backend-api/conversations?offset=0&limit=28", nil)
	storeConversation(r, 101, http.StatusOK, []byte(`{"items":["reseller A chat"]}`))
	if serveConversation(httptest.NewRecorder(), conversationKey(r, 202), time.Minute) {
		t.Fatal("another account received reseller A's chat list")
	}
	if !serveConversation(httptest.NewRecorder(), conversationKey(r, 101), time.Minute) {
		t.Fatal("the same account lost its cache")
	}
	if conversationKey(r, 0) != "" {
		t.Fatal("a request without an account must not be cached")
	}
}

func TestSessionWebsiteSeparatesSameUsername(t *testing.T) {
	for token, website := range map[string]int{"iso-a": 11, "iso-b": 22} {
		panelSess.Store(token, &panelGateSession{username: "test", websiteID: website, expires: time.Now().Add(time.Hour)})
		defer panelSess.Delete(token)
		r := httptest.NewRequest(http.MethodGet, "/", nil)
		r.AddCookie(&http.Cookie{Name: "ct_session", Value: token})
		if got := panelSessionWebsite(r); got != website {
			t.Fatalf("%s website = %d", token, got)
		}
	}
}
