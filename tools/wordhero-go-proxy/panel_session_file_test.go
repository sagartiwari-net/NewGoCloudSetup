package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPanelLoginIsNotWrittenToCookieFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "cookie.txt")
	c := Config{CookieFile: file, PanelDB: "panel", MySQLHost: "127.0.0.1", MySQLPort: "1", MySQLDB: "none"}
	saveRefreshedSession(c, 7, "panel-login")
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("a panel account's login reached cookie.txt")
	}
	c.PanelDB = ""
	saveRefreshedSession(c, 0, "local-login")
	if b, _ := os.ReadFile(file); string(b) != "local-login" {
		t.Fatalf("local run did not save: %q", b)
	}
}
