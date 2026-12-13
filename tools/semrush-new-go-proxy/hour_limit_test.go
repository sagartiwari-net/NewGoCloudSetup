package main

import "testing"

func TestDetectHourlyReportLimit(t *testing.T) {
	cases := []struct {
		body string
		want bool
	}{
		{`You've reached your report limit for this hour`, true},
		{`You’ve reached your report limit for this hour`, true},
		{`<p>You can continue in 0h 34m 40s. The page will refresh automatically.</p>`, false},
		{`You've used 10 free requests`, false},
		{``, false},
	}
	for _, tc := range cases {
		if got := detectHourlyReportLimit(tc.body); got != tc.want {
			t.Fatalf("detectHourlyReportLimit(%q)=%v want %v", tc.body, got, tc.want)
		}
	}
}
