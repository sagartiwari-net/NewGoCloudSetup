package main

import (
	"strings"
	"testing"
)

func TestIsRecloudSemrushBusyHTML(t *testing.T) {
	body := []byte(`<span>SERVER UNDER MAINTENANCE</span>
<h1>This Server Is Currently Under Maintenance</h1>
<p>Please switch to another available server from your dashboard</p>
<button>Switch Server on Dashboard</button>`)
	ok, reason := isRecloudSemrushBusyHTML(body)
	if !ok {
		t.Fatal("expected maintenance page to be busy")
	}
	if reason != "semrush_busy:server_under_maintenance" {
		t.Fatalf("reason=%q", reason)
	}
	msg := humanizeRecloudError("upstream_logged_out", reason)
	low := strings.ToLower(msg)
	if !strings.Contains(low, "maintenance") && !strings.Contains(low, "busy") {
		t.Fatalf("humanize=%q", msg)
	}
}

func TestIsRecloudSemrushBusyHTMLLegacy(t *testing.T) {
	ok, reason := isRecloudSemrushBusyHTML([]byte(`Please try with another server`))
	if !ok || reason != "semrush_busy:try_another_server" {
		t.Fatalf("ok=%v reason=%q", ok, reason)
	}
}

func TestIsRecloudSemrushBusyHTMLIgnoresNoxCSS(t *testing.T) {
	body := []byte(`<style>[data-testid="guru-limit-limit-modal"]::after{content:"please try with another server.";}
[data-test="trial-limit-popup"]::after{content:"please try with another server.";}
</style><title>Domain Overview</title><h1>Domain Overview</h1>`)
	ok, reason := isRecloudSemrushBusyHTML(body)
	if ok {
		t.Fatalf("nox CSS must not look busy, got reason=%q", reason)
	}
}
