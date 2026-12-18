// Local helper: capture Nox Site Audit tool cookies for Audit 1–3 (no server deploy).
//
//	cd panel/panel-api && NOX_PORTAL_JSON='[...]' go run ./cmd/capture-siteaudit
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"panel-api/automation"
	"panel-api/automation/noxtools"
)

func main() {
	raw := os.Getenv("NOX_PORTAL_JSON")
	if raw == "" {
		fmt.Fprintln(os.Stderr, "missing NOX_PORTAL_JSON")
		os.Exit(1)
	}
	var portal []automation.Cookie
	if err := json.Unmarshal([]byte(raw), &portal); err != nil {
		fmt.Fprintln(os.Stderr, "json:", err)
		os.Exit(1)
	}
	outDir := os.Getenv("COOKIE_DIR")
	if outDir == "" {
		outDir = "/tmp"
	}
	targets := []struct {
		name string
		url  string
		file string
	}{
		{"Audit 1", "https://siteaudit1.semrush.com.in/siteaudit/", "nox_aud1_cookies.json"},
		{"Audit 2", "https://siteaudit2.semrush.com.in/siteaudit/", "nox_aud2_cookies.json"},
		{"Audit 3", "https://siteaudit3.semrush.com.in/siteaudit/", "nox_aud3_cookies.json"},
	}
	if only := os.Getenv("SAUD_UPSTREAM"); only != "" {
		targets = []struct {
			name string
			url  string
			file string
		}{{"custom", only, filepath.Base(os.Getenv("COOKIE_FILE"))}}
		if targets[0].file == "." || targets[0].file == "" {
			targets[0].file = "nox_aud_pool_cookies.json"
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	var first []byte
	for _, t := range targets {
		out, err := noxtools.Recipe{}.Capture(ctx, portal, t.url)
		if err != nil {
			fmt.Fprintf(os.Stderr, "capture %s: %v\n", t.name, err)
			os.Exit(2)
		}
		names := map[string]bool{}
		for _, c := range out {
			names[c.Name] = true
			fmt.Printf("%s cookie name=%s domain=%s len=%d\n", t.name, c.Name, c.Domain, len(c.Value))
		}
		if !names["proxy_token"] {
			fmt.Fprintf(os.Stderr, "%s: no proxy_token\n", t.name)
			os.Exit(3)
		}
		b, err := json.Marshal(out)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		path := filepath.Join(outDir, t.file)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		fmt.Println("wrote", path, "bytes", len(b))
		if first == nil {
			first = b
		}
	}
	// Compatibility alias used by older local runners.
	alias := filepath.Join(outDir, "nox_aud_pool_cookies.json")
	if err := os.WriteFile(alias, first, 0o600); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	fmt.Println("wrote", alias, "(Audit 1 alias)")
}
