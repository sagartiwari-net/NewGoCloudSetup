package main

import "testing"

func TestLogoutIsAlwaysBlocked(t *testing.T) {
	for _, path := range []string{"/logout", "/logout/", "/LOGOUT", "//logout", "/dashboard/logout", "/ext-host/www.sellthetrend.com/logout", "/log-out", "/logout?x=1"} {
		if !isBlockedPath(path, Config{}) {
			t.Errorf("%s must be blocked without any config", path)
		}
	}
	for _, path := range []string{"/", "/dashboard/desk", "/dashboard/logout-report", "/js/logout.js"} {
		if isBlockedPath(path, Config{}) {
			t.Errorf("%s must stay open", path)
		}
	}
}
