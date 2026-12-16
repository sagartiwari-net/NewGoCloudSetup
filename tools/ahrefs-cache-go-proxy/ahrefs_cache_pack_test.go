package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/klauspost/compress/zstd"
)

func packCache() *acCache {
	enc, _ := zstd.NewWriter(nil, zstd.WithEncoderLevel(zstd.SpeedBetterCompression))
	dec, _ := zstd.NewReader(nil)
	return &acCache{enc: enc, dec: dec}
}

func TestPackIsByteExact(t *testing.T) {
	c := packCache()
	cases := []string{
		`["Ok",{"rows":[{"a":1,"b":"x\"y","c":[{"d":null},{"d":-1.50e+3}]},{"a":2,"b":"éé","c":[]}]}]`,
		`[{},{}]`, `[{"a":1},{"b":1}]`, `[{"a":1,"a":2},{"a":3,"a":4}]`, `"plain"`, `[1,2,3]`,
		`{ "spaced": 1 }`, `not json`, "\x01{\"a\":[1]}", `[{"a":1},{"a":2}]` + "\n",
	}
	for i := 0; i < 1; i++ {
		var sb bytes.Buffer
		sb.WriteString(`["Ok",{"rows":[`)
		for r := 0; r < 500; r++ {
			if r > 0 {
				sb.WriteByte(',')
			}
			fmt.Fprintf(&sb, `{"url":"https://example.com/p/%d","traffic":%d,"kw":["Some","%d"]}`, r, r*7919%1000, r%13)
		}
		sb.WriteString(`]}]`)
		cases = append(cases, sb.String())
	}
	for _, s := range cases {
		back, err := c.acUnpack(c.acPack([]byte(s)))
		if err != nil || string(back) != s {
			t.Fatalf("round trip %.60q: %v %.60q", s, err, back)
		}
	}
	big := []byte(cases[len(cases)-1])
	if p := c.acPack(big); !bytes.HasPrefix(p, acMarkColumn) && !bytes.HasPrefix(p, acMarkBrotli) {
		t.Fatal("strong form not chosen")
	}
	// records written before this change still read
	if back, err := c.acUnpack(c.enc.EncodeAll(big, nil)); err != nil || !bytes.Equal(back, big) {
		t.Fatal("old zstd record unreadable", err)
	}
}

func TestPackedInBackground(t *testing.T) {
	t.Setenv("AHREFS_CACHE_DIR", t.TempDir())
	t.Setenv("AHREFS_CACHE_DOMAIN_GB", "0.1")
	t.Setenv("AHREFS_CACHE_KEYWORD_GB", "0.05")
	acInit()
	defer func() { acInst = nil }()
	c := acInst
	k := acKey{4, 2}
	body := bytes.Repeat([]byte(`{"name":"x","value":1},`), 2000)
	body = append(append([]byte(`["Ok",[`), body[:len(body)-1]...), ']', ']')
	c.Put("domain", k, "application/json", body, false)
	if got, _, ok := c.Get("domain", k); !ok || !bytes.Equal(got, body) || !c.Has("domain", k) {
		t.Fatal("must be served right away, before it is written")
	}
	c.flush()
	acInit() // restart: read what reached the disk
	got, _, ok := acInst.Get("domain", k)
	if !ok || !bytes.Equal(got, body) {
		t.Fatal("packed record not readable after restart")
	}
}

// TM_REC=<dir of saved answers> prints the real saving.
func TestPackMeasure(t *testing.T) {
	dir := os.Getenv("TM_REC")
	if dir == "" {
		t.Skip("set TM_REC")
	}
	c := packCache()
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	var raw, old, packed, col int
	for _, f := range files {
		b, _ := os.ReadFile(f)
		p := c.acPack(b)
		back, err := c.acUnpack(p)
		if err != nil || !bytes.Equal(back, b) {
			t.Fatal(f, err)
		}
		if bytes.HasPrefix(p, acMarkColumn) {
			col++
		}
		raw, old, packed = raw+len(b), old+len(c.enc.EncodeAll(b, nil)), packed+len(p)
	}
	t.Logf("files=%d raw=%d old=%d new=%d column-wins=%d gain=%.2fx", len(files), raw, old, packed, col, float64(old)/float64(packed))
}
