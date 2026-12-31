package main

import (
	"database/sql"
	"encoding/json"
	"strings"
)

var seedMeterKeys = map[string]bool{
	"credits":       true,
	"exports":       true,
	"exports_daily": true,
	"per_min_limit": true,
	"words":         true,
	"images":        true,
}

func toolUsesPerMinute(name string) bool {
	n := strings.ToLower(name)
	return strings.Contains(n, "semrush") || strings.Contains(n, "ahrefs")
}

func knownCatalogTool(name string) bool {
	if toolUsesPerMinute(name) {
		return true
	}
	for _, tool := range localTools {
		if tool.name == name {
			return true
		}
	}
	switch name {
	case "Ahrefs with cache", "WriteHuman", "WordHero", "QuillBot", "GPTZero", "HIX Bypass":
		return true
	}
	return false
}

func enforcedLimits(name string) []limitDef {
	n := strings.ToLower(strings.TrimSpace(name))
	switch {
	case strings.Contains(n, "ahrefs") && strings.Contains(n, "cache"):
		return append([]limitDef{}, ahrefsCacheLimits...)
	case strings.Contains(n, "ahrefs"):
		return append([]limitDef{}, creditsExports...)
	case strings.Contains(n, "semrush"):
		return append([]limitDef{}, credits...)
	}
	switch name {
	case "ChatGPT", "Claude AI", "GPTZero":
		return append([]limitDef{}, credits...)
	case "WriteHuman", "WordHero":
		return append([]limitDef{}, writeHumanLimits...)
	case "HIX Bypass":
		return append([]limitDef{}, wordLimits...)
	case "Academi":
		return append([]limitDef{}, checkLimits...)
	}
	return nil
}

func rewriteCatalog(name string, current []limitDef) []limitDef {
	enforced := enforcedLimits(name)
	out := []limitDef{}
	have := map[string]bool{}
	if enforced != nil {
		out = append(out, enforced...)
		for _, def := range enforced {
			have[def.Key] = true
		}
	}
	for _, def := range current {
		if def.Key == "" || have[def.Key] {
			continue
		}
		if knownCatalogTool(name) && seedMeterKeys[def.Key] {
			continue
		}
		out = append(out, def)
		have[def.Key] = true
	}
	return out
}

func pruneWebsiteLimits(toolName string, catalog []limitDef, limits map[string]int) map[string]int {
	if limits == nil {
		limits = map[string]int{}
	}
	allowed := map[string]bool{}
	defs := catalog
	if knownCatalogTool(toolName) {
		defs = rewriteCatalog(toolName, catalog)
	}
	for _, def := range defs {
		allowed[def.Key] = true
	}
	if toolUsesPerMinute(toolName) {
		allowed["per_min_limit"] = true
	}
	for key := range limits {
		if !allowed[key] {
			delete(limits, key)
		}
	}
	return limits
}

func ensureCatalogLimits(db *sql.DB) {
	rows, err := db.Query(`SELECT id, name, COALESCE(limits_json, 'null') FROM tools`)
	if err != nil {
		return
	}
	type toolRow struct {
		id   int
		name string
		raw  string
		defs []limitDef
	}
	tools := []toolRow{}
	for rows.Next() {
		var row toolRow
		if rows.Scan(&row.id, &row.name, &row.raw) != nil {
			continue
		}
		row.defs = parseLimitDefs([]byte(row.raw))
		tools = append(tools, row)
	}
	rows.Close()

	for _, tool := range tools {
		if !knownCatalogTool(tool.name) {
			continue
		}
		next := rewriteCatalog(tool.name, tool.defs)
		encoded := "null"
		if len(next) > 0 {
			raw, _ := json.Marshal(next)
			encoded = string(raw)
		} else if strings.TrimSpace(tool.raw) != "" && strings.TrimSpace(tool.raw) != "null" {
			encoded = "[]"
		}
		if encoded != tool.raw {
			_, _ = db.Exec(`UPDATE tools SET limits_json=? WHERE id=?`, encoded, tool.id)
		}
		syncKnownWebsiteLimits(db, tool.id, tool.name, next)
	}
}

func syncKnownWebsiteLimits(db *sql.DB, toolID int, toolName string, catalog []limitDef) {
	rows, err := db.Query(`SELECT id, COALESCE(default_limits_json, '{}') FROM websites WHERE tool_id=?`, toolID)
	if err != nil {
		return
	}
	type site struct {
		id  int
		raw string
	}
	sites := []site{}
	for rows.Next() {
		var item site
		if rows.Scan(&item.id, &item.raw) != nil {
			continue
		}
		sites = append(sites, item)
	}
	rows.Close()

	allowed := map[string]bool{}
	for _, def := range catalog {
		allowed[def.Key] = true
	}
	if toolUsesPerMinute(toolName) {
		allowed["per_min_limit"] = true
	}

	for _, item := range sites {
		defaults := map[string]int{}
		_ = json.Unmarshal([]byte(item.raw), &defaults)
		if defaults == nil {
			defaults = map[string]int{}
		}
		before, _ := json.Marshal(defaults)
		defaults = pruneWebsiteLimits(toolName, catalog, defaults)
		if toolName == "WordHero" {
			if _, ok := defaults["words"]; !ok {
				defaults["words"] = 10000
			}
			if _, ok := defaults["images"]; !ok {
				defaults["images"] = 50
			}
		}
		after, _ := json.Marshal(defaults)
		if string(after) != string(before) {
			_, _ = db.Exec(`UPDATE websites SET default_limits_json=? WHERE id=?`, string(after), item.id)
		}
		dropUnusedMeters(db, item.id, allowed)
	}
}

func dropUnusedMeters(db *sql.DB, websiteID int, allowed map[string]bool) {
	rows, err := db.Query(`SELECT m.id, m."key" FROM user_meters m JOIN panel_users u ON u.id=m.user_id WHERE u.website_id=? AND m.is_custom=0`, websiteID)
	if err != nil {
		return
	}
	type meter struct {
		id  int
		key string
	}
	list := []meter{}
	for rows.Next() {
		var item meter
		if rows.Scan(&item.id, &item.key) != nil {
			continue
		}
		list = append(list, item)
	}
	rows.Close()
	for _, item := range list {
		if allowed[item.key] {
			continue
		}
		if !seedMeterKeys[item.key] {
			continue
		}
		_, _ = db.Exec(`DELETE FROM user_meters WHERE id=?`, item.id)
	}
}

func websiteToolLimits(db *sql.DB, websiteID int) (string, []limitDef) {
	var name, raw string
	if db.QueryRow(`SELECT t.name, COALESCE(t.limits_json, '[]') FROM websites w JOIN tools t ON t.id=w.tool_id WHERE w.id=?`, websiteID).Scan(&name, &raw) != nil {
		return "", nil
	}
	return name, parseLimitDefs([]byte(raw))
}

func toolLimitsByID(db *sql.DB, toolID int) (string, []limitDef) {
	var name, raw string
	if db.QueryRow(`SELECT name, COALESCE(limits_json, '[]') FROM tools WHERE id=?`, toolID).Scan(&name, &raw) != nil {
		return "", nil
	}
	return name, parseLimitDefs([]byte(raw))
}
