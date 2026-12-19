package main

import "testing"

func TestScriptAssetGuestHTMLDoesNotMarkLogout(t *testing.T) {
	body := []byte(`<html><script>window.analytics.setDefaults("user_type", "unlogged");</script></html>`)
	bad, reason := isLoggedOutBody(403, "/jsi18n/", "text/html; charset=utf-8", body)
	if bad {
		t.Fatalf("script asset 403 guest HTML must not mark logout, got %s", reason)
	}
	bad, reason = isLoggedOutBody(403, "/__static__/webpack/runtime.abc.js", "text/html", body)
	if bad {
		t.Fatalf("static js 403 guest HTML must not mark logout, got %s", reason)
	}
}

func TestProjectsGuestHTMLStillMarksLogout(t *testing.T) {
	body := []byte(`<html><script>window.analytics.setDefaults("user_type", "unlogged");</script></html>`)
	bad, reason := isLoggedOutBody(200, "/projects/", "text/html; charset=utf-8", body)
	if !bad || reason != "unlogged_analytics_marker" {
		t.Fatalf("guest projects page must still mark logout, bad=%v reason=%s", bad, reason)
	}
}

func TestJSI18nPath(t *testing.T) {
	if !isJSI18nPath("/jsi18n/") || !isJSI18nPath("/jsi18n") || isJSI18nPath("/projects/") {
		t.Fatal("jsi18n path detection failed")
	}
}

func TestProjectsLoggedInHTMLDoesNotMarkLogout(t *testing.T) {
	body := []byte(`<html><script>window.analytics.setDefaults("user_type", "admin_free");</script></html>`)
	bad, reason := isLoggedOutBody(200, "/projects/", "text/html; charset=utf-8", body)
	if bad {
		t.Fatalf("logged-in projects page must not mark logout, got %s", reason)
	}
}
