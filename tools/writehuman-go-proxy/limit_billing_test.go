package main

import "testing"

func TestSameUsernameIsBilledPerWebsite(t *testing.T) {
	db := limitTestDB(t)
	for _, token := range []string{"limit-a", "limit-a", "limit-b"} {
		r := limitTestRequest(token, "/")
		user, err := panelSessionUsername(r)
		if err != nil {
			t.Fatal(err)
		}
		panelMeterCharge(user, panelSessionWebsite(r), whWordsKey, whWordsLabel, "/x", 1)
	}
	a, b, eventsA, eventsB := limitTestUsed(t, db)
	if a != 2 || b != 1 || eventsA != 2 || eventsB != 1 {
		t.Fatalf("used A=%d B=%d events A=%d B=%d, want 2 1 2 1", a, b, eventsA, eventsB)
	}
	if _, err := db.Exec(`UPDATE user_meters SET used=7 WHERE user_id=9202`); err != nil {
		t.Fatal(err)
	}
	if !panelMeterAllow("test", 9101, whWordsKey, 1) || panelMeterAllow("test", 9102, whWordsKey, 1) {
		t.Fatal("a full limit on one website must block only that website")
	}
}
