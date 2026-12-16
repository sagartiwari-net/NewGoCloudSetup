package main

// Cache analytics: one small row per /v4 data request, so the panel can show how much of the traffic came
// from the official Ahrefs site and how much from our cache. Rows are queued and written in batches, so the
// request path never waits on the database.

import (
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"
)

type cacheEvent struct {
	at       time.Time
	host     string
	user     string
	class    string
	tag      string
	status   int
	endpoint string
	target   string
}

var cacheEvCh = make(chan cacheEvent, 8192)

// tmCacheSource: "cache" (served without touching Ahrefs), "official" (went to Ahrefs), "mixed" (batch with
// some rows from each). Every status is kept so errors are visible too.
func tmCacheSource(tag string) string {
	switch tag {
	case "HIT", "HIT-ROWS", "LOCAL-EXPORT", "FREE-EXPORT":
		return "cache"
	case "PART":
		return "mixed"
	}
	return "official"
}

// tmCacheTarget digs the thing the user looked up (domain / url / keyword) out of the request, for the panel log.
func tmCacheTarget(r *http.Request, body []byte) string {
	raw := r.URL.Query().Get("input")
	if raw == "" {
		raw = string(body)
	}
	var v any
	if json.Unmarshal([]byte(raw), &v) != nil {
		return ""
	}
	var found []string
	var walk func(o any, depth int)
	walk = func(o any, depth int) {
		if depth > 6 || len(found) >= 3 {
			return
		}
		switch t := o.(type) {
		case map[string]any:
			for k, x := range t {
				switch k {
				case "target", "url", "domain", "keyword", "mainDomain":
					if sv, ok := x.(string); ok && sv != "" {
						found = append(found, sv)
						continue
					}
				case "keywords", "targets", "urls":
					if arr, ok := x.([]any); ok {
						n := 0
						for _, e := range arr {
							if sv, ok := e.(string); ok {
								if n < 2 {
									found = append(found, sv)
								}
								n++
							}
						}
						if n > 2 {
							found = append(found, "+"+strconvItoa(n-2)+" more")
						}
						continue
					}
				}
				walk(x, depth+1)
			}
		case []any:
			for _, e := range t {
				walk(e, depth+1)
			}
		}
	}
	walk(v, 0)
	out := strings.Join(found, ", ")
	if len(out) > 200 {
		out = out[:200]
	}
	return strings.ToValidUTF8(out, "") // a cut multi-byte letter would make MySQL reject the whole row
}

func strconvItoa(n int) string {
	b := []byte{}
	if n == 0 {
		return "0"
	}
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func tmCacheRecord(r *http.Request, host, user, class, tag string, status int, reqBody []byte) {
	if r == nil || !strings.HasPrefix(r.URL.Path, "/v4/") {
		return
	}
	if class == "" && tag == "" {
		return // page-shell / settings calls: never cacheable, no credits, not worth tracking
	}
	ev := cacheEvent{at: time.Now(), host: host, user: user, class: class, tag: tag, status: status, endpoint: strings.TrimPrefix(r.URL.Path, "/v4/"), target: tmCacheTarget(r, reqBody)}
	select {
	case cacheEvCh <- ev:
	default: // queue full: drop the row rather than slow the request
	}
}

func tmCacheEventsStart() {
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		var batch []cacheEvent
		ready := false
		flush := func() {
			if len(batch) == 0 {
				return
			}
			db, err := openAhrefsPanel()
			if err != nil {
				return
			}
			if !ready {
				if err := ensureCacheEventsTable(db); err != nil {
					log.Printf("[CACHE-EVENTS] create table: %v", err)
					return
				}
				ready = true
			}
			ist := time.FixedZone("IST", 5*3600+1800)
			// look the websites up first: the panel DB has a single connection, so no lookup may run inside the transaction
			wids := make([]int, len(batch))
			for i, e := range batch {
				wids[i] = ahrefsWebsiteIDForUser(db, e.user, e.host)
			}
			tx, err := db.Begin()
			if err != nil {
				return
			}
			for i, e := range batch {
				wid := wids[i]
				_, _ = tx.Exec(`INSERT INTO cache_events (ts, day, website_id, username, class, source, tag, status, endpoint, target) VALUES (?,?,?,?,?,?,?,?,?,?)`,
					e.at.UTC().Format(time.RFC3339), e.at.In(ist).Format("2006-01-02"), wid, e.user, e.class, tmCacheSource(e.tag), e.tag, e.status, e.endpoint, e.target)
			}
			if err := tx.Commit(); err != nil {
				log.Printf("[CACHE-EVENTS] commit: %v", err)
			}
			batch = batch[:0]
		}
		for {
			select {
			case e := <-cacheEvCh:
				batch = append(batch, e)
				if len(batch) >= 200 {
					flush()
				}
			case <-t.C:
				flush()
			}
		}
	}()
}

// cache_events in both dialects: the server panel is MySQL, the local sandbox SQLite. The index is created
// separately because neither accepts the other's form; "already exists" errors are expected and ignored.
const cacheEventsMySQL = `CREATE TABLE IF NOT EXISTS cache_events (
	id BIGINT PRIMARY KEY AUTO_INCREMENT, ts VARCHAR(40) NOT NULL, day VARCHAR(10) NOT NULL, website_id INT NOT NULL DEFAULT 0,
	username VARCHAR(190) NOT NULL DEFAULT '', class VARCHAR(32) NOT NULL DEFAULT '', source VARCHAR(16) NOT NULL, tag VARCHAR(32) NOT NULL DEFAULT '',
	status INT NOT NULL DEFAULT 0, endpoint VARCHAR(190) NOT NULL DEFAULT '', target VARCHAR(255) NOT NULL DEFAULT '')`

const cacheEventsSQLite = `CREATE TABLE IF NOT EXISTS cache_events (
	id INTEGER PRIMARY KEY AUTOINCREMENT, ts TEXT NOT NULL, day TEXT NOT NULL, website_id INTEGER NOT NULL DEFAULT 0,
	username TEXT NOT NULL DEFAULT '', class TEXT NOT NULL DEFAULT '', source TEXT NOT NULL, tag TEXT NOT NULL DEFAULT '',
	status INTEGER NOT NULL DEFAULT 0, endpoint TEXT NOT NULL DEFAULT '', target TEXT NOT NULL DEFAULT '')`

func ensureCacheEventsTable(db *sql.DB) error {
	if _, err := db.Exec(cacheEventsMySQL); err != nil {
		if _, err = db.Exec(cacheEventsSQLite); err != nil {
			return err
		}
	}
	_, _ = db.Exec(`ALTER TABLE cache_events ADD COLUMN target VARCHAR(255) NOT NULL DEFAULT ''`) // older table
	_, _ = db.Exec(`CREATE INDEX idx_cache_events_day ON cache_events (day, website_id)`)
	return nil
}
