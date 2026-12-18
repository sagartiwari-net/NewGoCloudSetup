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
