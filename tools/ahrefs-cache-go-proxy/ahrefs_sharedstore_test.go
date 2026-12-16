package main

import (
	"os"
	"testing"

	filecache "ahrefs-proxy/barstore"
)

// Runs only against a live Bar copy: AHREFS_BARSTORE_URL + AHREFS_BAR_STORE_SECRET.
func TestSharedStoreLive(t *testing.T) {
	u := os.Getenv("AHREFS_BARSTORE_URL")
	if u == "" {
		t.Skip("no live Bar")
	}
	s := newBaRemote(u, os.Getenv("AHREFS_BAR_STORE_SECRET"))
	if err := s.Put(filecache.KindURL, "shared-test.example/", []byte(`{"dr":42}`), "u"); err != nil {
		t.Fatal(err)
	}
	rec, ok, err := s.Get(filecache.KindURL, "shared-test.example/")
	if err != nil || !ok || string(rec.Payload) != `{"dr":42}` {
		t.Fatalf("ok=%v err=%v rec=%+v", ok, err, rec)
	}
	if _, ok, err := s.Get(filecache.KindURL, "never.example/"); ok || err != nil {
		t.Fatalf("miss expected: ok=%v err=%v", ok, err)
	}
	bad := newBaRemote(u, "wrong-secret-wrong-secret")
	if _, _, err := bad.Get(filecache.KindURL, "shared-test.example/"); err == nil {
		t.Fatal("wrong secret accepted")
	}
}
