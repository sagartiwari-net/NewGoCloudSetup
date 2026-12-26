package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"testing"
)

func TestBakeEHuntExtensionIncludesOfficialToolbarIcons(t *testing.T) {
	cases := []struct {
		name  string
		icons map[string]string
	}{
		{
			name: "rank",
			icons: map[string]string{
				"icons/icon.png":   "d1d97f11a5da6c87",
				"icons/ehicon.png": "a1f4b79d52897369",
			},
		},
		{
			name: "tags",
			icons: map[string]string{
				"icons/icon.png":    "9bb7916e7b78dc0e",
				"icons/icon128.png": "f6cbb74b01d0fcd2",
				"icons/search.png":  "377094a31aa86edc",
				"icons/home.png":    "7d52d3606263c8e8",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			zipBytes, err := bakeEHuntExtension(tc.name, "http://127.0.0.1:6611", "127.0.0.1")
			if err != nil {
				t.Fatalf("bake %s: %v", tc.name, err)
			}
			zr, err := zip.NewReader(bytes.NewReader(zipBytes), int64(len(zipBytes)))
			if err != nil {
				t.Fatalf("open zip: %v", err)
			}
			files := map[string]*zip.File{}
			for _, f := range zr.File {
				files[f.Name] = f
			}

			manifestFile, ok := files["manifest.json"]
			if !ok {
				t.Fatal("baked zip missing manifest.json")
			}
			raw, err := readZipFile(manifestFile)
			if err != nil {
				t.Fatalf("read manifest: %v", err)
			}
			var manifest map[string]any
			if err := json.Unmarshal(raw, &manifest); err != nil {
				t.Fatalf("parse manifest: %v", err)
			}
			for _, path := range manifestIconPaths(manifest) {
				if _, ok := files[path]; !ok {
					t.Fatalf("baked %s zip missing manifest icon %s", tc.name, path)
				}
			}

			for path, wantPrefix := range tc.icons {
				f, ok := files[path]
				if !ok {
					t.Fatalf("baked %s zip missing %s", tc.name, path)
				}
				body, err := readZipFile(f)
				if err != nil {
					t.Fatalf("read %s: %v", path, err)
				}
				if len(body) < 8 || string(body[:8]) != "\x89PNG\r\n\x1a\n" {
					t.Fatalf("%s is not a PNG", path)
				}
				sum := sha256.Sum256(body)
				got := hex.EncodeToString(sum[:])
				if got[:16] != wantPrefix {
					t.Fatalf("%s hash prefix = %s, want official %s", path, got[:16], wantPrefix)
				}
			}
		})
	}
}

func manifestIconPaths(manifest map[string]any) []string {
	var paths []string
	if icons, ok := manifest["icons"].(map[string]any); ok {
		for _, v := range icons {
			if s, ok := v.(string); ok && s != "" {
				paths = append(paths, s)
			}
		}
	}
	if action, ok := manifest["action"].(map[string]any); ok {
		switch icon := action["default_icon"].(type) {
		case string:
			if icon != "" {
				paths = append(paths, icon)
			}
		case map[string]any:
			for _, v := range icon {
				if s, ok := v.(string); ok && s != "" {
					paths = append(paths, s)
				}
			}
		}
	}
	return paths
}

func readZipFile(f *zip.File) ([]byte, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(rc); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
