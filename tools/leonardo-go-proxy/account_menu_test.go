package main

import (
	"strings"
	"testing"
)

func TestAccountMenuScriptEscapesUsername(t *testing.T) {
	out := accountMenuScript(`</script><img src=x onerror="a()">`)
	if strings.Count(out, "</script>") != 1 || strings.Contains(out, "<img") {
		t.Fatalf("username broke out of the script: %.200s", out)
	}
	if out = accountMenuScript("demo_user"); !strings.Contains(out, `window.__tmUser="demo_user";`) {
		t.Fatalf("username missing: %.200s", out)
	}
}
