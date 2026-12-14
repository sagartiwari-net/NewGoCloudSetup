package main

import (
	"strings"
	"testing"
)

func TestBuildDomainReplacementsKeepsCDNHostnamesIntact(t *testing.T) {
	cfg := Config{
		TargetURL: "https://members.helium10.com",
		CDNURL:    "https://members.helium10.com",
		PublicHost: "hhlm.upays.in",
		ExtraCDNDomains: []string{
			"app.helium10.com",
			"re-cdn.helium10.com",
		},
	}
	pairs := buildDomainReplacements("https", "hhlm.amzpremium.com", cfg)
	body := []byte(`
const hostCheck = "app.helium10.com";
const membersCheck = "members.helium10.com";
const fullApp = "https://app.helium10.com/remoteEntry.js";
const fullMembers = "https://members.helium10.com/black-box/products";
const owner = "https://hhlm.upays.in/dashboard";
`)
	out := string(rewriteBody(body, pairs))
	if !strings.Contains(out, `const hostCheck = "app.helium10.com"`) {
		t.Fatalf("raw CDN hostname must stay a hostname, got:\n%s", out)
	}
	if !strings.Contains(out, "https://hhlm.amzpremium.com/extra-cdn-0/remoteEntry.js") {
		t.Fatalf("full CDN URL should map through extra-cdn:\n%s", out)
	}
	if !strings.Contains(out, "https://hhlm.amzpremium.com/black-box/products") {
		t.Fatalf("members URL should map to public host:\n%s", out)
	}
	if !strings.Contains(out, `"hhlm.amzpremium.com"`) || strings.Contains(out, `"members.helium10.com"`) {
		t.Fatalf("raw members host should become public host:\n%s", out)
	}
	if !strings.Contains(out, "https://hhlm.amzpremium.com/dashboard") {
		t.Fatalf("owner upays URL should rewrite to tenant host:\n%s", out)
	}
}
