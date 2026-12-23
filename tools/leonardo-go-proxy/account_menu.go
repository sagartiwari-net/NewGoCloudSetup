package main

import (
	_ "embed"
	"encoding/json"
)

//go:embed account_menu.js
var accountMenuJS string

// accountMenuScript replaces the shared account's profile menu with the panel
// user's own name. json.Marshal escapes <, > and &, so a name cannot end the tag.
func accountMenuScript(username string) string {
	name, err := json.Marshal(username)
	if err != nil {
		name = []byte(`""`)
	}
	return "<script data-tm-account-menu=\"1\">window.__tmUser=" + string(name) + ";\n" + accountMenuJS + "</script>"
}
