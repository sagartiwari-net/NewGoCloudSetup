package main

import (
	"sync"
	"testing"
	"time"
)

func TestLogoutReasonNeedsLogin(t *testing.T) {
	for reason, want := range map[string]bool{"logged_out": true, "logged_out_401": true, "logged_out_403": true, "empty_cookie": true, "probe_waf_keep": false, "no_access_token": false, "build_request": false} {
		if got := logoutReasonNeedsLogin(reason); got != want {
			t.Errorf("%s = %v", reason, got)
		}
	}
}

func TestFirstWithin(t *testing.T) {
	var seen sync.Map
	if !firstWithin(&seen, 1, time.Minute) || firstWithin(&seen, 1, time.Minute) || !firstWithin(&seen, 2, time.Minute) {
		t.Fatal("signal throttle is wrong")
	}
}
