package main

import "testing"

func TestRemoveUdemyDiscountNotice(t *testing.T) {
	notice := `{&quot;title&quot;:&quot;We&#x27;re sorry, but you are not eligible for this discount&quot;,&quot;udStyle&quot;:&quot;warning&quot;}`
	other := `{&quot;title&quot;:&quot;Saved&quot;}`
	for in, want := range map[string]string{
		`{&quot;uiMessages&quot;:[` + notice + `]}`:               `{&quot;uiMessages&quot;:[]}`,
		`{&quot;uiMessages&quot;:[` + notice + `,` + other + `]}`: `{&quot;uiMessages&quot;:[` + other + `]}`,
		`{&quot;uiMessages&quot;:[` + other + `]}`:                `{&quot;uiMessages&quot;:[` + other + `]}`,
	} {
		if got := string(removeUdemyDiscountNotice([]byte(in))); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}

func TestTurbopackRuntimeMatchesPageChunks(t *testing.T) {
	cfg := Config{TargetURL: "https://www.udemy.com", CDNURL: "https://www.udemy.com", ExtraCDNDomains: []string{"https://frontends.udemycdn.com"}}
	pairs := buildDomainReplacements("https", "udmy.example.test", cfg)
	js := `let t="https://frontends.udemycdn.com/app/_next/"`
	want := `self.TURBOPACK_CHUNK_SUFFIX="";let t="https://udmy.example.test/extra-cdn-0/app/_next/"`
	if got := string(rewriteTurbopackRuntime("/extra-cdn-0/app/_next/static/chunks/turbopack-afbd0a7b.js", []byte(js), pairs)); got != want {
		t.Errorf("runtime: got %s, want %s", got, want)
	}
	if got := string(rewriteTurbopackRuntime("/extra-cdn-0/app/_next/static/chunks/be05e62f.js", []byte(js), pairs)); got != js {
		t.Errorf("other chunk changed: %s", got)
	}
	if got := string(versionTurbopackRuntime([]byte(`src="/x/turbopack-afbd0a7b.js"`))); got != `src="/x/turbopack-afbd0a7b.js?tm=1"` {
		t.Errorf("html: got %s", got)
	}
}
