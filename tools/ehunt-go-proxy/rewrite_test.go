package main

import (
	"strings"
	"testing"
)

func TestRewriteBodyRemovesCheckLoginLockout(t *testing.T) {
	in := []byte("window.location.assign(`${E}${pe}?re=${e}`);SG=hG(vG,`checkLogin`,e=>bG?new Promise(()=>{}):_G.get(),{fulfilled:({result:e})=>{!e.logged&&!bG&&(bG=!0,CG(),it())},rejected:()=>{bG||(bG=!0,it())}});")
	out := string(rewriteBody(in, nil))
	if strings.Contains(out, "window.location.assign(`${E}${pe}?re=${e}`)") {
		t.Fatalf("it() assign should be neutralized:\n%s", out)
	}
	if strings.Contains(out, "bG?new Promise(()=>{}):_G.get()") {
		t.Fatalf("check-login hang lockout should be removed:\n%s", out)
	}
	if !strings.Contains(out, "e=>_G.get()") {
		t.Fatalf("check-login should always call _G.get():\n%s", out)
	}
	if strings.Contains(out, "bG||(bG=!0,it())") || strings.Contains(out, "!e.logged&&!bG&&(bG=!0,CG(),it())") {
		t.Fatalf("bG permanent lock flags should be softened:\n%s", out)
	}
}

func TestBustJSModuleSpecifiersChangesCacheKey(t *testing.T) {
	in := []byte("import(`./remoteEntry-DUFaftYA.js`);from\"./core.js\";import(\"./hostInit-CQefNzz2.js?x=1\")")
	out := string(bustJSModuleSpecifiers(in))
	for _, want := range []string{
		"import(`./remoteEntry-DUFaftYA.js?h10v=7`)",
		"from\"./core.js?h10v=7\"",
		"import(\"./hostInit-CQefNzz2.js?h10v=7\")",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("missing %s in\n%s", want, out)
		}
	}
}

func TestEffectiveExtraCDNKeepsConfiguredIndex(t *testing.T) {
	cfg := Config{ExtraCDNDomains: []string{"app.helium10.com", "re-cdn.helium10.com"}}
	got := effectiveExtraCDNDomains(cfg)
	if got[0] != "app.helium10.com" || got[1] != "re-cdn.helium10.com" {
		t.Fatalf("configured order changed: %#v", got)
	}
	if len(got) < 4 {
		t.Fatalf("builtin hosts should be appended: %#v", got)
	}
}

func TestStripHeliumVWORemovesBodyHide(t *testing.T) {
	in := []byte(`<head><!-- Start VWO Async SmartCode -->
<script>var hide_element = "body";</script>
<!-- End VWO Async SmartCode --><title>Helium 10</title></head>`)
	out := string(stripHeliumVWO(in))
	if strings.Contains(out, "VWO") || strings.Contains(out, `hide_element = "body"`) {
		t.Fatalf("VWO anti-flicker snippet should be removed:\n%s", out)
	}
	if !strings.Contains(out, "<title>Helium 10</title>") {
		t.Fatalf("rest of head should stay:\n%s", out)
	}
}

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
