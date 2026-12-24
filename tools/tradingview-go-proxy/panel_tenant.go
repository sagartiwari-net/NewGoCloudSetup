package main

import (
	"database/sql"
	"strings"
)

func panelWebsiteIDForDomain(db *sql.DB, host string) int {
	if db == nil {
		return 0
	}
	host = strings.TrimSpace(host)
	bare := panelHostOnly(host)
	var id int
	_ = db.QueryRow(`SELECT id FROM websites
		WHERE lower(trim(domain)) IN (lower(trim(?)), lower(trim(?)))
		ORDER BY id ASC LIMIT 1`, host, bare).Scan(&id)
	return id
}

func panelWebsiteSameTool(db *sql.DB, publicHost string, websiteID int) bool {
	if db == nil || websiteID <= 0 {
		return false
	}
	var n int
	err := db.QueryRow(`SELECT COUNT(*) FROM websites w
		JOIN websites owner ON owner.tool_id = w.tool_id
		WHERE w.id = ?
		  AND (lower(trim(owner.domain)) = lower(trim(?)) OR lower(trim(owner.domain)) = lower(trim(?)))`,
		websiteID, publicHost, panelHostOnly(publicHost)).Scan(&n)
	return err == nil && n > 0
}
