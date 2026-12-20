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

// From the live log: these answers marked healthy accounts as logged out.
func TestTranslationJSONDoesNotMarkLogout(t *testing.T) {
	body := []byte(`{"auth":{"signup":"Already registered? Log in","hourly":"You reached your report limit for this hour"}}`)
	for _, p := range []string{"/on-page-seo-checker/locales/en/translation.json", "/some-tool/i18n/en.json"} {
		if bad, why := isLoggedOutBody(200, p, "application/json", body); bad {
			t.Fatalf("%s must not mark logout, got %s", p, why)
		}
	}
}

func TestErrorPageDoesNotMarkLogout(t *testing.T) {
	body := []byte(`<html><script>window.analytics.setDefaults("user_type", "unlogged");</script></html>`)
	for _, st := range []int{404, 410, 500, 502} {
		if bad, why := isLoggedOutBody(st, "/siteaudit/campaign/1/review/issues/", "text/html; charset=utf-8", body); bad {
			t.Fatalf("status %d error page must not mark logout, got %s", st, why)
		}
	}
	if bad, _ := isLoggedOutBody(200, "/", "text/html; charset=utf-8", body); !bad {
		t.Fatal("a real guest page must still mark logout")
	}
}
