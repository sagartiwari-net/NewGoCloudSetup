package main

import (
	"os"
	"strings"
	"testing"
)

func TestBrowserCacheScript(t *testing.T) {
	acInst = &acCache{}
	defer func() { acInst = nil }()
	s := tmBrowserCacheScript()
	if !strings.Contains(s, `"keRemainingSearches"`) || strings.Contains(s, "__DENY__") {
		t.Fatal("deny list not filled in")
	}
	t.Setenv("AHREFS_BROWSER_CACHE", "0")
	if tmBrowserCacheScript() != "" {
		t.Fatal("switch off ignored")
	}
	if d := os.Getenv("TM_DUMP"); d != "" {
		os.Setenv("AHREFS_BROWSER_CACHE", "1")
		os.WriteFile(d, []byte(tmBrowserCacheScript()+tmFreshScript()), 0644)
	}
}
