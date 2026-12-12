package main

import (
	"testing"
)

func TestMarkhorSpentSessionKeyPerSite(t *testing.T) {
	k1 := markhorSpentSessionKey("sid1", "https://sm01.markhorseotool.com")
	k2 := markhorSpentSessionKey("sid1", "https://sm02.markhorseotool.com")
	if k1 == k2 || k1 != "sid1|sm01" || k2 != "sid1|sm02" {
		t.Fatalf("unexpected keys %q %q", k1, k2)
	}
	markhorSpentSessions.Store(k1, true)
	markhorSpentSessions.Store(k2, true)
	markhorClearSpentForSession("sid1")
	if _, ok := markhorSpentSessions.Load(k1); ok {
		t.Fatal("sm01 spent not cleared")
	}
	if _, ok := markhorSpentSessions.Load(k2); ok {
		t.Fatal("sm02 spent not cleared")
	}
}

func TestMarkhorBLBodySpent(t *testing.T) {
	if !markhorBLBodySpent([]byte(`{"out":1}`)) {
		t.Fatal("out:1")
	}
	if markhorBLBodySpent([]byte(`timeout`)) {
		t.Fatal("generic error not spent")
	}
}