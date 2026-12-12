package main

import (
	"strings"
	"testing"
)

func TestMarkhorPoolOneMomentNotHealthySignal(t *testing.T) {
	oneMoment := []byte(`<!DOCTYPE html><html><head><title>One moment</title></head><body><div id="mh-bl-wait">One moment...</div><script data-mh-bl="1">signed out</script></body></html>`)
	if !markhorPoolOneMomentHTML(oneMoment) {
		t.Fatal("expected one moment detection")
	}
	if markhorPoolSignedOutHTML(oneMoment) {
		t.Fatal("one moment must not count as signed-out shell")
	}
	signedOut := []byte(`<h1>You have been signed out</h1><p>Your Markhor session has ended.</p>`)
	if !markhorPoolSignedOutHTML(signedOut) {
		t.Fatal("short signed-out shell")
	}
	huge := []byte(strings.Repeat("x", 70<<10) + "You have been signed out")
	if markhorPoolSignedOutHTML(huge) {
		t.Fatal("large HTML must not count as markhor signed-out")
	}
}

func TestMarkhorPoolChallengeSpent(t *testing.T) {
	if !markhorPoolChallengeSpent([]byte(`{"out":1}`)) {
		t.Fatal("out:1 is spent enroll")
	}
	if markhorPoolChallengeSpent([]byte(`{"c":"abc123"}`)) {
		t.Fatal("valid challenge is not spent")
	}
}