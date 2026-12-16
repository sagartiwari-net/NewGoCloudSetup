package main

import (
	"bytes"
	"fmt"
	"math/rand"
	"os"
	"testing"
	"time"
)

func testCache(t *testing.T, capMB int) *acCache {
	t.Setenv("AHREFS_CACHE_DIR", t.TempDir())
	t.Setenv("AHREFS_CACHE_DOMAIN_GB", fmt.Sprintf("%f", float64(capMB)/1024))
	t.Setenv("AHREFS_CACHE_KEYWORD_GB", "0.05")
	t.Setenv("AHREFS_CACHE_PACK", "0") // write at once; the background packer has its own test
	os.Unsetenv("AHREFS_CACHE")
	acInit()
	if acInst == nil {
		t.Fatal("not init")
	}
	return acInst
}

func TestCacheRoundTripAndRestart(t *testing.T) {
	c := testCache(t, 200)
	k := acKey{1, 2, 3}
	body := bytes.Repeat([]byte(`["Ok",{"rows":[1,2,3]}]`), 500)
	c.Put("domain", k, "application/json", body, false)
	got, ct, ok := c.Get("domain", k)
	if !ok || !bytes.Equal(got, body) || ct != "application/json" {
		t.Fatal("miss/mismatch")
	}
	dir := os.Getenv("AHREFS_CACHE_DIR")
	acInst = nil
	t.Setenv("AHREFS_CACHE_DIR", dir)
	acInit()
	got, _, ok = acInst.Get("domain", k)
	if !ok || !bytes.Equal(got, body) {
		t.Fatal("not persisted")
	}
}

func TestCacheEvictionKeepsRecentlyServed(t *testing.T) {
	c := testCache(t, 200) // 200 MB cap, 64 MB segments
	mk := func(i int) []byte {
		b := make([]byte, 400<<10)
		rand.New(rand.NewSource(int64(i))).Read(b)
		return b
	}
	hotK := acKey{9}
	c.Put("domain", hotK, "application/json", mk(0), false)
	for i := 1; i < 900; i++ { // ~350MB of incompressible-ish data > cap
		var k acKey
		k[0], k[1], k[2] = byte(i), byte(i>>8), 7
		c.Put("domain", k, "application/json", mk(i), false)
		if i%20 == 0 {
			if _, _, ok := c.Get("domain", hotK); !ok {
				t.Fatalf("hot entry lost at i=%d", i)
			}
		}
	}
	cs := c.cls["domain"]
	if cs.used > cs.cap+acSegmentBytes {
		t.Fatalf("over cap: used=%d cap=%d", cs.used, cs.cap)
	}
	if cs.evicted == 0 {
		t.Fatal("expected evictions")
	}
	if _, _, ok := c.Get("domain", acKey{1, 0, 7}); ok {
		t.Fatal("oldest cold entry should be gone")
	}
}

func TestSignedRowsExpire(t *testing.T) {
	c := testCache(t, 100)
	soon := time.Now().UTC().Add(10 * time.Minute).Format("2006-01-02T15:04:05")
	later := time.Now().UTC().Add(40 * time.Hour).Format("2006-01-02T15:04:05")
	kSoon, kLater, kPlain := acKey{5}, acKey{6}, acKey{7}
	c.Put("domain", kSoon, "application/json", []byte(`["Ok",{"signatureInfo":{"notAfter":"`+soon+`Z"}}]`), false)
	c.Put("domain", kLater, "application/json", []byte(`["Ok",{"signatureInfo":{"notAfter":"`+later+`Z"}}]`), false)
	c.Put("domain", kPlain, "application/json", []byte(`["Ok",{"rows":[]}]`), false)
	if _, _, ok := c.Get("domain", kSoon); ok {
		t.Fatal("signature expires within margin -> must miss")
	}
	if _, _, ok := c.Get("domain", kLater); !ok {
		t.Fatal("far signature should hit")
	}
	if _, _, ok := c.Get("domain", kPlain); !ok {
		t.Fatal("unsigned should hit")
	}
}

func TestStoreOKOnlyCleanSuccess(t *testing.T) {
	if !acStoreOK(200, []byte(`["Ok",{"rows":[]}]`)) {
		t.Fatal("ok body must be storable")
	}
	for _, bad := range []string{
		`["Error",["ReportsLimitReached",["FairUseLimitReached",["Member"]]]]`,
		`["Err",1]`, `{"error":"x"}`, `null`, ``,
	} {
		if acStoreOK(200, []byte(bad)) {
			t.Fatalf("must not store %q", bad)
		}
	}
	if acStoreOK(500, []byte(`["Ok",{}]`)) {
		t.Fatal("non-200 must not store")
	}
}

func TestSignedExpiryEscapedJSON(t *testing.T) {
	// seGetTopPages style: the signature lives in an escaped JSON string inside the body.
	body := []byte(`["Ok",{"rows":[{"signed":"{\"signatureInfo\":{\"notAfter\":\"2026-12-17T11:09:37Z\",\"signature\":\"x\"}}"}]}]`)
	if acSignedExpiry(body) == 0 {
		t.Fatal("escaped notAfter must be detected")
	}
	plain := []byte(`["Ok",{"signatureInfo":{"notAfter":"2026-12-17T11:09:37Z"}}]`)
	if acSignedExpiry(plain) == 0 {
		t.Fatal("plain notAfter must be detected")
	}
	if acSignedExpiry([]byte(`["Ok",{"rows":[]}]`)) != 0 {
		t.Fatal("unsigned must not expire")
	}
}
