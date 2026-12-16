package main

import (
	"database/sql"
	"log"
	"strings"
)

// ensureAhrefsCacheResellers adds "Ahrefs with cache" for Tanveer and T4 Toolz next to their old Ahrefs.
// It only creates a website that is missing; an existing row (name, limits, cookie, product) is never edited.
// No product is mapped, so nobody can open a new site until an admin maps one.
func ensureAhrefsCacheResellers(db *sql.DB) {
	var tanveer int64
	_ = db.QueryRow(`SELECT id FROM operators WHERE username=?`, "Tanveer").Scan(&tanveer)
	ensureAhrefsCacheSite(db, "Tanveer Ahrefs with cache", "neref.prideseotools.com", "pdneref", positive(tanveer))

	// T4 Toolz has no seeded reseller: whoever manages their old Ahrefs also gets the new one.
	ensureAhrefsCacheSite(db, "T4 Toolz Ahrefs with cache", "neref.t4toolz.com", "t4neref",
		idList(db, `SELECT o.operator_id FROM operator_websites o JOIN websites w ON w.id=o.website_id WHERE lower(trim(w.domain))=?`, "ah2.t4toolz.com"))
}

func ensureAhrefsCacheSite(db *sql.DB, name, domain, slug string, operators []int64) {
	var toolID, websiteID int64
	if db.QueryRow(`SELECT id FROM tools WHERE name=?`, ahrefsCacheToolName).Scan(&toolID) != nil || toolID <= 0 {
		return
	}
	if db.QueryRow(`SELECT id FROM websites WHERE lower(trim(domain))=?`, domain).Scan(&websiteID) == nil {
		return
	}
	limits := ""
	_ = db.QueryRow(`SELECT COALESCE(default_limits_json, '') FROM websites WHERE lower(trim(domain))=?`, "neref.upays.in").Scan(&limits)
	if strings.TrimSpace(limits) == "" {
		limits = `{"credits":100,"exports":20,"exports_daily":10000}`
	}
	res, err := db.Exec(`INSERT INTO websites (tool_id, name, domain, secret_key, session_duration, default_limits_json, session_security_enabled, access_slug)
		VALUES (?,?,?,?,30,?,1,?)`, toolID, name, domain, newSiteKey(), limits, slug)
	if err != nil {
		log.Printf("%s website: %v", name, err)
		return
	}
	websiteID, _ = res.LastInsertId()
	log.Printf("added %s website %d at %s", name, websiteID, domain)
	for _, opID := range operators {
		// a new website has no assignments yet, so a plain insert is enough (and works on SQLite too)
		if _, err := db.Exec(`INSERT INTO operator_websites (operator_id, website_id) VALUES (?,?)`, opID, websiteID); err != nil {
			log.Printf("%s: assign reseller %d: %v", name, opID, err)
		}
		if chats := idList(db, `SELECT id FROM telegram_destinations WHERE reseller_id=? AND enabled=1`, opID); len(chats) > 0 {
			ids := make([]int, len(chats))
			for i, c := range chats {
				ids[i] = int(c)
			}
			attachRoute(db, int(websiteID), ids)
		}
	}
}

func positive(id int64) []int64 {
	if id > 0 {
		return []int64{id}
	}
	return nil
}

func idList(db *sql.DB, query string, arg any) []int64 {
	rows, err := db.Query(query, arg)
	if err != nil {
		return nil
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if rows.Scan(&id) == nil {
			out = append(out, id)
		}
	}
	return out
}
