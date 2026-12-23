package main

import "testing"

func TestSameUsernameIsBilledPerWebsite(t *testing.T) {
	db := limitTestDB(t)
	// The same report on two websites must count on both.
	for _, c := range [][2]string{{"limit-a", "one.com"}, {"limit-a", "two.com"}, {"limit-b", "one.com"}} {
		r := limitTestRequest(c[0], "/analytics/overview/?q="+c[1])
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		semrushRecordCredit(r)
	}
	a, b, eventsA, eventsB := limitTestUsed(t, db)
	if a != 2 || b != 1 || eventsA != 2 || eventsB != 1 {
		t.Fatalf("used A=%d B=%d events A=%d B=%d, want 2 1 2 1", a, b, eventsA, eventsB)
	}
}
