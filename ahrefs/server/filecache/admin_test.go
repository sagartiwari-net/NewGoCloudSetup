package filecache

import (
	"testing"
)

func TestLookupListDelete(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(Config{Dir: dir, Enabled: true, TTLHours: 72, URLCapGB: 1, KWCapGB: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()

	body := []byte(`["Ok",{"page":{"stats":{"url_rating":1}},"root_domain":{"stats":{"domain_rating":2}}}]`)
	key := NormalizeURL("https://Browse-Test.Example/")
	if err := s.PutAhrefsBody(KindURL, key, body, "upstream"); err != nil {
		t.Fatal(err)
	}
	m, ok, err := s.Lookup(KindURL, key)
	if err != nil || !ok || m.Key != key || m.Display != key {
		t.Fatalf("lookup ok=%v m=%+v err=%v", ok, m, err)
	}

	items, next, err := s.ListPage(KindURL, "", 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.Key == key {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("list missing key; items=%d next=%q", len(items), next)
	}

	ok, err = s.Delete(KindURL, key)
	if err != nil || !ok {
		t.Fatalf("delete ok=%v err=%v", ok, err)
	}
	_, ok, err = s.Lookup(KindURL, key)
	if err != nil || ok {
		t.Fatalf("after delete still present ok=%v err=%v", ok, err)
	}
}

func TestResolveKeywordQuery(t *testing.T) {
	if got := ResolveKeywordQuery("Hello World", "US"); got != "us\x00hello world" {
		t.Fatalf("got %q", got)
	}
	if got := ResolveKeywordQuery("uk|Coffee Beans", ""); got != "uk\x00coffee beans" {
		t.Fatalf("got %q", got)
	}
}

func TestNextShardID(t *testing.T) {
	if nextShardID("00") != "01" || nextShardID("0f") != "10" || nextShardID("fe") != "ff" || nextShardID("ff") != "" {
		t.Fatalf("bad nextShardID")
	}
}
