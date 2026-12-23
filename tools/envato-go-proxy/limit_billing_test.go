package main

import "testing"

func TestSameUsernameIsBilledPerWebsite(t *testing.T) {
	db := limitTestDB(t)
	// The same file on two websites must count on both.
	for _, c := range [][2]string{{"limit-a", "photo-one.zip"}, {"limit-a", "photo-two.zip"}, {"limit-b", "photo-one.zip"}} {
		r := limitTestRequest(c[0], "/")
		recordEnvatoDownload(envatoSessionUsername(r), envatoSessionWebsite(r), c[1], c[1])
	}
	a, b, eventsA, eventsB := limitTestUsed(t, db)
	if a != 2 || b != 1 || eventsA != 2 || eventsB != 1 {
		t.Fatalf("used A=%d B=%d events A=%d B=%d, want 2 1 2 1", a, b, eventsA, eventsB)
	}
}
