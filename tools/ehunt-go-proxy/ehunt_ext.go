package main

// EHunt-specific extension packaging.
//
// EHunt ships TWO Chrome extensions from the Chrome Web Store:
//   - EHunt - Etsy Rank Tool          (ext id pmpgnefoilpinnblccjddomajohmbpko)
//   - Etsy Tags Tool for EHunt        (ext id gklpapkocdbjkkhnjbfoggglolmjcpfn)
//
// Both extensions' content scripts run on *.etsy.com, and both call
// api.ehunt.ai / ehunt.ai from background.js plus the dashboard reaches
// them through externally_connectable.matches.
//
// This file adds routes to serve custom-baked zips of each extension where
// every ehunt.ai / api.ehunt.ai reference has been rewritten to the proxy's
// own public origin, and the manifest's externally_connectable.matches /
// host_permissions include our origin so the dashboard-under-proxy can
// still postMessage to them.
//
// /ext-install-rank   /extension-rank.zip
// /ext-install-tags   /extension-tags.zip
// /ext-install        — combined landing (lists both)
// /extension.zip      — defaults to the Rank zip (legacy single-ext route)

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const (
	ehExtRankID      = "pmpgnefoilpinnblccjddomajohmbpko"
	ehExtTagsID      = "gklpapkocdbjkkhnjbfoggglolmjcpfn"
	ehExtRankDir     = "extension-rank"
	ehExtTagsDir     = "extension-tags"
	ehExtRankLabel   = "EHunt — Etsy Rank Tool"
	ehExtTagsLabel   = "Etsy Tags Tool for EHunt"
	ehExtRankZipName = "ehunt-rank-extension.zip"
	ehExtTagsZipName = "ehunt-tags-extension.zip"
)

// ehuntHostReplacer swaps EHunt's own domains for the proxy's public origin
// (used for js/css/html files inside the extension).
func ehuntHostReplacer(origin, hostOnly string) *strings.Replacer {
	o := strings.TrimRight(origin, "/")
	return strings.NewReplacer(
		// Longest matches first so "api.ehunt.ai" doesn't get eaten by "ehunt.ai".
		"https://api.ehunt.ai", o,
		"https://devapi.ehunt.ai", o,
		"https://dev.ehunt.ai", o,
		"https://ai.ehunt.ai", o,
		"https://ehunt.ai", o,
		"https://dev.etsyhunt.com", o,
		"https://etsyhunt.com", o,
		"http://api.ehunt.ai", o,
		"http://ehunt.ai", o,
		"//api.ehunt.ai", "//"+hostOnly,
		"//devapi.ehunt.ai", "//"+hostOnly,
		"//dev.ehunt.ai", "//"+hostOnly,
		"//ai.ehunt.ai", "//"+hostOnly,
		"//ehunt.ai", "//"+hostOnly,
		"//dev.etsyhunt.com", "//"+hostOnly,
		"//etsyhunt.com", "//"+hostOnly,
		"api.ehunt.ai", hostOnly,
		"devapi.ehunt.ai", hostOnly,
		"dev.ehunt.ai", hostOnly,
		"ai.ehunt.ai", hostOnly,
		"ehunt.ai", hostOnly,
		"dev.etsyhunt.com", hostOnly,
		"etsyhunt.com", hostOnly,
	)
}

// patchEHuntManifest rewrites manifest.json in-memory to:
//   - add proxy origin to externally_connectable.matches (dashboard → extension)
//   - add proxy origin to host_permissions / optional_host_permissions
//   - leave content_scripts.matches on etsy.com alone (those must stay)
//
// The JSON edit runs INSTEAD of the host-text replacer for manifest.json, so
// legal match patterns like "*://*.etsyhunt.com/*" are preserved verbatim
// (a string replace would mangle them into "*://*.127.0.0.1/*").
func patchEHuntManifest(raw []byte, origin string) []byte {
	var m map[string]interface{}
	if err := json.Unmarshal(raw, &m); err != nil {
		return raw
	}
	o := strings.TrimRight(origin, "/") + "/*"

	// addOnce walks arr and returns a new slice with v appended if not already
	// present; works on []interface{} with string elements.
	addOnce := func(arr []interface{}, v string) []interface{} {
		for _, x := range arr {
			if s, ok := x.(string); ok && s == v {
				return arr
			}
		}
		return append(arr, v)
	}

	// externally_connectable.matches
	if ec, ok := m["externally_connectable"].(map[string]interface{}); ok {
		if matches, ok := ec["matches"].([]interface{}); ok {
			matches = addOnce(matches, o)
			ec["matches"] = matches
			m["externally_connectable"] = ec
		}
	}
	// host_permissions
	if hp, ok := m["host_permissions"].([]interface{}); ok {
		m["host_permissions"] = addOnce(hp, o)
	}
	// optional_host_permissions
	if hp, ok := m["optional_host_permissions"].([]interface{}); ok {
		m["optional_host_permissions"] = addOnce(hp, o)
	}

	out, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return raw
	}
	return out
}

// bakeEHuntExtension zips the named extension (rank|tags) with every
// ehunt.ai / api.ehunt.ai reference rewritten to the proxy's public origin.
func bakeEHuntExtension(name, origin, hostOnly string) ([]byte, error) {
	var templateDir string
	switch name {
	case "rank":
		templateDir = ehExtRankDir
	case "tags":
		templateDir = ehExtTagsDir
	default:
		return nil, fmt.Errorf("unknown ehunt extension: %q", name)
	}
	extDir, err := resolveExtensionDirNamed(templateDir)
	if err != nil {
		return nil, err
	}
	replacer := ehuntHostReplacer(origin, hostOnly)

	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	err = filepath.WalkDir(extDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(extDir, path)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, ".") {
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		baseName := filepath.Base(path)
		lower := strings.ToLower(baseName)
		ext := strings.ToLower(filepath.Ext(baseName))
		content := raw
		if lower == "manifest.json" {
			// Manifest gets only the JSON-level edit — never the text replacer.
			// Running the replacer on it would mangle legal match patterns like
			// "*://*.etsyhunt.com/*" into "*://*.127.0.0.1/*", which Chrome then
			// treats as a different host and the install log fills with warnings.
			content = patchEHuntManifest(raw, origin)
		} else if ext == ".js" || ext == ".html" || ext == ".json" || ext == ".css" || ext == ".txt" {
			content = []byte(replacer.Replace(string(raw)))
		}
		w, err := zw.Create(rel)
		if err != nil {
			return err
		}
		_, err = w.Write(content)
		return err
	})
	if err != nil {
		_ = zw.Close()
		return nil, err
	}
	if err := zw.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// resolveExtensionDirNamed finds <dir> next to the binary or in the cwd.
// Mirrors resolveExtensionDir() but takes the directory name as an argument,
// so the two EHunt extensions can share the lookup logic.
func resolveExtensionDirNamed(dir string) (string, error) {
	candidates := []string{dir}
	if exe, err := os.Executable(); err == nil {
		candidates = append(candidates, filepath.Join(filepath.Dir(exe), dir))
	}
	if wd, err := os.Getwd(); err == nil {
		candidates = append(candidates, filepath.Join(wd, dir))
	}
	seen := map[string]bool{}
	for _, c := range candidates {
		c = filepath.Clean(c)
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		st, err := os.Stat(c)
		if err == nil && st.IsDir() {
			return c, nil
		}
	}
	return "", fmt.Errorf("extension template %q not found (looked next to binary and cwd)", dir)
}

func ehExtInstallIndexHandler(w http.ResponseWriter, r *http.Request) {
	cfg := loadConfig()
	origin, _ := publicOriginFromRequest(r, cfg)
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	fmt.Fprintf(w, `<!DOCTYPE html>
<html lang="en"><head>
<meta charset="UTF-8"><meta name="viewport" content="width=device-width,initial-scale=1">
<title>Install EHunt Extensions</title>
<style>
body{font-family:system-ui,-apple-system,"Segoe UI",sans-serif;background:#eef1f6;color:#0f172a;margin:0;min-height:100vh;display:flex;align-items:center;justify-content:center;padding:24px}
.wrap{max-width:720px;width:100%%;background:#fff;border-radius:20px;box-shadow:0 18px 50px rgba(15,23,42,.08);padding:32px}
h1{font-size:22px;margin:0 0 6px}
.lead{color:#64748b;font-size:14px;line-height:1.5;margin-bottom:22px}
.grid{display:grid;grid-template-columns:1fr 1fr;gap:16px}
.card{border:1px solid #e2e8f0;border-radius:14px;padding:18px}
.card h2{font-size:15px;margin:0 0 6px}
.card p{color:#64748b;font-size:13px;line-height:1.5;margin:0 0 12px}
.btn{display:inline-block;padding:10px 14px;border-radius:10px;background:#0f172a;color:#fff;font-size:13px;font-weight:600;text-decoration:none}
.btn:hover{background:#1e293b}
.origin{font-family:ui-monospace,monospace;font-size:12px;background:#f1f5f9;padding:8px 10px;border-radius:8px;margin-bottom:18px;word-break:break-all;color:#334155}
ol{padding-left:18px;color:#64748b;font-size:13px;line-height:1.6;margin:18px 0 0}
code{background:#f1f5f9;padding:1px 5px;border-radius:5px;font-size:12px}
@media (max-width:620px){.grid{grid-template-columns:1fr}}
</style></head><body>
<div class="wrap">
  <h1>Install EHunt extensions</h1>
  <p class="lead">Two extensions power the EHunt experience on Etsy. Remove any older copies, then load each one unpacked from its zip.</p>
  <div class="origin">Baked for: %s</div>
  <div class="grid">
    <div class="card">
      <h2>%s</h2>
      <p>Product &amp; shop analysis on every Etsy page.</p>
      <a class="btn" href="/extension-rank.zip">Download Rank Tool (.zip)</a>
    </div>
    <div class="card">
      <h2>%s</h2>
      <p>Best listing tags and keywords for Etsy SEO.</p>
      <a class="btn" href="/extension-tags.zip">Download Tags Tool (.zip)</a>
    </div>
  </div>
  <ol>
    <li>Open <code>chrome://extensions</code> and remove any older EHunt / Etsy Tags extension.</li>
    <li>Enable <strong>Developer mode</strong> (top-right).</li>
    <li>Unzip each file into its own folder.</li>
    <li>Click <strong>Load unpacked</strong> and pick each folder.</li>
    <li>Open the dashboard from the panel access link first, then use the extension on Etsy.</li>
  </ol>
</div></body></html>`, origin, ehExtRankLabel, ehExtTagsLabel)
}

func ehExtRankZipHandler(w http.ResponseWriter, r *http.Request) {
	serveEHuntZip(w, r, "rank", ehExtRankZipName)
}

func ehExtTagsZipHandler(w http.ResponseWriter, r *http.Request) {
	serveEHuntZip(w, r, "tags", ehExtTagsZipName)
}

func serveEHuntZip(w http.ResponseWriter, r *http.Request, name, filename string) {
	cfg := loadConfig()
	origin, hostOnly := publicOriginFromRequest(r, cfg)
	zipBytes, err := bakeEHuntExtension(name, origin, hostOnly)
	if err != nil {
		log.Printf("[EXT:%s] ❌ bake failed origin=%s: %v", name, origin, err)
		http.Error(w, "Failed to build extension package", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	w.Header().Set("Content-Length", fmt.Sprintf("%d", len(zipBytes)))
	w.Header().Set("Cache-Control", "no-store")
	log.Printf("[EXT:%s] ✅ served %s for origin=%s (%d bytes)", name, filename, origin, len(zipBytes))
	_, _ = w.Write(zipBytes)
}

// patchEHuntAllowList neutralises EHunt's own anti-mirror domain check so the
// SPA keeps running when it's served from the proxy host. The upstream HTML
// contains an obfuscated snippet (via atob) that reads window.location.hostname
// and, if it isn't in a hard-coded allow list (ehunt.ai / etsyhunt.com / dev /
// localhost / 127.0.0.1), top-level redirects back to https://ehunt.ai.
//
// Instead of rewriting the obfuscated allowList (base64 strings, varying
// variable names, likely to break on SPA updates), we replace the one unique
// line that pulls the current hostname with a constant "localhost". That
// leaves the obfuscation intact but makes the check always pass.
func patchEHuntAllowList(body []byte) []byte {
	if len(body) == 0 {
		return body
	}
	// The snippet appears twice in the SSR'd HTML (once per Nuxt pass);
	// replace every occurrence or the second one still redirects.
	needle := []byte(`var _0x2 = window[a + b][c + d];`)
	patched := []byte(`var _0x2 = "localhost";`)
	return bytes.ReplaceAll(body, needle, patched)
}

func bytesReplaceOnce(body, old, new []byte) []byte {
	if i := indexBytes(body, old); i >= 0 {
		out := make([]byte, 0, len(body)+len(new)-len(old))
		out = append(out, body[:i]...)
		out = append(out, new...)
		out = append(out, body[i+len(old):]...)
		return out
	}
	return body
}

// indexBytes is a thin wrapper so this file does not force a bytes import on
// callers that already pull one in.
func indexBytes(haystack, needle []byte) int { return bytesIndex(haystack, needle) }
func bytesIndex(haystack, needle []byte) int { return bytes.Index(haystack, needle) }
