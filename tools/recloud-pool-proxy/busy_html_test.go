package main

import "testing"

func TestIsSemrushServerBusyHTML(t *testing.T) {
	cases := []struct {
		name string
		body string
		want bool
		code string
	}{
		{
			name: "maintenance badge",
			body: `<div>SERVER UNDER MAINTENANCE</div><h1>This Server Is Currently Under Maintenance</h1>`,
			want: true,
			code: "semrush_busy:server_under_maintenance",
		},
		{
			name: "switch server button",
			body: `<button>Switch Server on Dashboard</button>`,
			want: true,
			code: "semrush_busy:server_under_maintenance",
		},
		{
			name: "legacy try another",
			body: `<p>Please try with another server</p>`,
			want: true,
			code: "semrush_busy:try_another_server",
		},
		{
			name: "nox css content must not false-trigger",
			body: `<style>[data-test="trial-limit-popup"]::after{content:"please try with another server.";}</style>
<title>Domain Overview</title><h1>Domain Overview</h1>`,
			want: false,
		},
		{
			name: "normal projects page",
			body: `<title>Projects - Semrush</title><h1>Projects</h1>`,
			want: false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, reason := isSemrushServerBusyHTML([]byte(tc.body))
			if ok != tc.want {
				t.Fatalf("busy=%v want %v reason=%q", ok, tc.want, reason)
			}
			if tc.want && reason != tc.code {
				t.Fatalf("reason=%q want %q", reason, tc.code)
			}
		})
	}
}
