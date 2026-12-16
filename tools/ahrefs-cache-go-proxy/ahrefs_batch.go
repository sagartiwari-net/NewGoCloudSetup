package main

// Batch Analysis per-target cache. Each target's row is kept in the shared Bar domain store
// (barstore = copy of ahrefs/server/filecache) next to the Bar toolbar fields, so the same
// domain serves both Batch and the Bar. A request is split per target: cached rows are reused,
// only missing targets go to Ahrefs, and the answer is rebuilt in the user's own order.

import (
	"bytes"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	filecache "ahrefs-proxy/barstore"
)

var (
	baStore                                                baStorage
	baRowsHit, baRowsMiss, baReqFull, baReqPart, baReqCold atomic.Int64
)

// baMergeOn: answer a Batch list from stored per-target rows, and answer its CSV export locally.
// ON by default; AHREFS_BATCH_MERGE=0 turns it off. Known and accepted: the CSV's Organic Value and
// Paid Cost can differ by 1 cent from Ahrefs' own export (the API gives whole cents only).
var baMergeOn = os.Getenv("AHREFS_BATCH_MERGE") != "0"

func baInit(root string) {
	if os.Getenv("AHREFS_BATCH_ROWS") == "0" {
		return
	}
	if u := os.Getenv("AHREFS_BARSTORE_URL"); u != "" {
		baStore = newBaRemote(u, os.Getenv("AHREFS_BAR_STORE_SECRET"))
		log.Printf("[BATCH-ROWS] per-target cache on (shared with Bar at %s)", u)
		return
	}
	st, err := filecache.Open(filecache.Config{
		Dir: baDir(root), URLCapGB: acEnvGBInt("AHREFS_BARSTORE_GB", 80), KWCapGB: acEnvGBInt("AHREFS_BARSTORE_KW_GB", 20), Enabled: true,
	})
	if err != nil {
		log.Printf("[BATCH-ROWS] disabled: %v", err)
		return
	}
	baStore = st
	log.Printf("[BATCH-ROWS] per-target cache on (Bar store)")
}

// baDir: where the Bar domain store lives. On the server this must be Bar's own folder
// (AHREFS_BAR_FILE_CACHE_DIR, e.g. /var/lib/toolsmandi/ahrefs-cache on the first SSD) and NOT the new cache disk.
func baDir(root string) string {
	if d := os.Getenv("AHREFS_BARSTORE_DIR"); d != "" {
		return d
	}
	return filepath.Join(root, "barstore")
}

func acEnvGBInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil && v > 0 {
		return v
	}
	return def
}

type baPlan struct {
	envelope map[string]json.RawMessage
	targets  []json.RawMessage
	keys     []string
	cached   map[string]json.RawMessage // key -> row
	missing  []int                      // indexes into targets
	missKeys map[string]bool
	signed   json.RawMessage
	filter   string
}

type baTargetT struct {
	Target   string `json:"target"`
	Mode     string `json:"mode"`
	Protocol string `json:"protocol"`
}

// baMakePlan returns nil when the request cannot be handled per target (other modes/protocols).
func baMakePlan(body []byte, readCache bool) *baPlan {
	if baStore == nil {
		return nil
	}
	var env map[string]json.RawMessage
	if json.Unmarshal(body, &env) != nil {
		return nil
	}
	var raws []json.RawMessage
	if json.Unmarshal(env["targets"], &raws) != nil || len(raws) == 0 {
		return nil
	}
	p := &baPlan{filter: baFilterSuffix(env["filter"]), envelope: env, targets: raws, cached: map[string]json.RawMessage{}, missKeys: map[string]bool{}}
	now := time.Now().Unix()
	mergeable := true
	for _, raw := range raws {
		var t baTargetT
		if json.Unmarshal(raw, &t) != nil || t.Target == "" {
			return nil
		}
		if t.Mode != "subdomains" || t.Protocol != "both" {
			mergeable = false // exports of other modes are not rebuilt locally yet
		}
	}
	readCache = readCache && mergeable
	for i, raw := range raws {
		var t baTargetT
		json.Unmarshal(raw, &t)
		k, _ := baKey(t, p.filter)
		p.keys = append(p.keys, k)
		if _, seen := p.cached[k]; seen || p.missKeys[k] {
			continue
		}
		if readCache {
			if rec, ok, _ := baStore.Get(filecache.KindURL, k); ok {
				var pl map[string]json.RawMessage
				if json.Unmarshal(rec.Payload, &pl) == nil && len(pl["ba"]) > 0 {
					var exp int64
					json.Unmarshal(pl["ba_exp"], &exp)
					if exp == 0 || now < exp {
						p.cached[k] = pl["ba"]
						if p.signed == nil && len(pl["si"]) > 0 {
							p.signed = pl["si"]
						}
						continue
					}
				}
			}
		}
		p.missKeys[k] = true
		p.missing = append(p.missing, i)
	}
	return p
}

// subsetBody is the request for the targets that are not cached.
func (p *baPlan) subsetBody() []byte {
	var sub []json.RawMessage
	seen := map[string]bool{}
	for _, i := range p.missing {
		if seen[p.keys[i]] {
			continue
		}
		seen[p.keys[i]] = true
		sub = append(sub, p.targets[i])
	}
	env := map[string]json.RawMessage{}
	for k, v := range p.envelope {
		env[k] = v
	}
	env["targets"], _ = json.Marshal(sub)
	b, _ := json.Marshal(env)
	return b
}

func someNum(v json.RawMessage) float64 {
	var a []json.RawMessage
	if json.Unmarshal(v, &a) != nil || len(a) != 2 {
		return 0
	}
	var f float64
	if json.Unmarshal(a[1], &f) == nil {
		return f
	}
	var s string
	if json.Unmarshal(a[1], &s) == nil {
		f, _ = strconv.ParseFloat(s, 64)
	}
	return f
}

// baSaveRow stores one Batch row. Verified against the Bar's own tbGetHeaderV3 (cnn.com):
//
//	Bar PAGE        == Batch mode "exact"  on the page URL  (backlinks, refdomains, keywords, traffic, UR)
//	Bar ROOT_DOMAIN == Batch mode "domain" on the host (www.cnn.com), NOT "subdomains".
//
// So only those two modes feed the Bar record; "subdomains" rows never touch Bar fields.
// The full row is kept only while answering from rows is switched on (otherwise it is dead weight).
func baSaveRow(key string, shared bool, row json.RawMessage, si json.RawMessage) {
	var r map[string]json.RawMessage
	if json.Unmarshal(row, &r) != nil {
		return
	}
	var tg baTargetT
	var wrap struct {
		Target baTargetT `json:"target"`
	}
	if json.Unmarshal(row, &wrap) == nil {
		tg = wrap.Target
	}
	if tg.Protocol == "both" && (tg.Mode == "subdomains" || tg.Mode == "exact") && baDefaultFilter(key) {
		barKey := filecache.NormalizeURL(tg.Target)
		pl := map[string]any{}
		if rec, ok, _ := baStore.Get(filecache.KindURL, barKey); ok {
			json.Unmarshal(rec.Payload, &pl)
		}
		set := func(name, field string) {
			if f := someNum(r[field]); f != 0 {
				pl[name] = f
			} else {
				delete(pl, name)
			}
		}
		if tg.Mode == "subdomains" {
			set("dr", "dr")
			set("ar", "ar")
			set("bl", "backlinks")
			set("rd", "refdomains")
			set("kw", "org_keywords")
			set("st", "org_traffic")
			set("tv", "org_value")
			set("paid_kw", "paid_keywords")
			set("paid_ads", "paid_ads")
			set("paid_traffic", "paid_traffic")
			set("paid_cost", "paid_value")
		} else {
			set("ur", "ur")
			set("p_bl", "backlinks")
			set("p_rd", "refdomains")
			set("p_kw", "org_keywords")
			set("p_st", "org_traffic")
			set("p_tv", "org_value")
			set("p_paid_kw", "paid_keywords")
			set("p_paid_ads", "paid_ads")
			set("p_paid_traffic", "paid_traffic")
			set("p_paid_cost", "paid_value")
		}
		b, _ := json.Marshal(pl)
		baStore.Put(filecache.KindURL, barKey, b, "u")
	}
	if baMergeOn {
		pl := map[string]any{"ba": row, "ba_exp": acSignedExpiry(row)}
		if len(si) > 0 {
			pl["si"] = si
		}
		b, _ := json.Marshal(pl)
		baStore.Put(filecache.KindURL, key, b, "u")
	}
}

// baDefaultFilter: row keys of non-default filters start with "ba|" and must never feed Bar fields.
func baDefaultFilter(key string) bool {
	return !strings.HasPrefix(key, "ba|") || strings.Contains(key, "||")
}

func baRows(body []byte) ([]json.RawMessage, map[string]json.RawMessage, bool) {
	var top []json.RawMessage
	if json.Unmarshal(body, &top) != nil || len(top) != 2 {
		return nil, nil, false
	}
	var tag string
	if json.Unmarshal(top[0], &tag) != nil || tag != "Ok" {
		return nil, nil, false
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(top[1], &obj) != nil {
		return nil, nil, false
	}
	var rows []json.RawMessage
	if json.Unmarshal(obj["rows"], &rows) != nil {
		return nil, nil, false
	}
	return rows, obj, true
}

func baRowKey(row json.RawMessage, filter string) (string, bool) {
	var r struct {
		Target baTargetT `json:"target"`
	}
	if json.Unmarshal(row, &r) != nil || r.Target.Target == "" {
		return "", false
	}
	return baKey(r.Target, filter)
}

// baKey: subdomains+both rows are the same thing the Bar stores per domain, so they share its key.
// Every other mode/protocol gets its own key (never mixed into Bar numbers).
func baKey(t baTargetT, filter string) (key string, shared bool) {
	n := filecache.NormalizeURL(t.Target)
	return "ba|" + t.Mode + "|" + t.Protocol + "|" + filter + "|" + n, false
}

// baFilterSuffix: the default table filter (monthly volume) is "no suffix"; any other filter
// object gets its own rows so numbers computed under a different filter are never mixed in.
func baFilterSuffix(raw json.RawMessage) string {
	var buf bytes.Buffer
	if json.Compact(&buf, bytes.TrimSpace(raw)) != nil {
		return strings.TrimSpace(string(raw))
	}
	t := buf.String()
	if t == "" || t == "null" || t == `{"volumeMode":"monthly"}` {
		return ""
	}
	return t
}

// baSaveResponse stores every row of an Ahrefs answer (only when the request was per-target eligible).
func baSaveResponse(body []byte, filter string) {
	rows, obj, ok := baRows(body)
	if !ok {
		return
	}
	for _, row := range rows {
		if k, sh := baRowKey(row, filter); k != "" {
			baSaveRow(k, sh, row, obj["signed_input"])
		}
	}
}

// baAssemble builds the answer in the user's order. official = rows just fetched (may be nil).
func (p *baPlan) assemble(official map[string]json.RawMessage) ([]byte, bool) {
	out := make([]json.RawMessage, 0, len(p.keys))
	for i, k := range p.keys {
		row, ok := official[k]
		if !ok {
			row, ok = p.cached[k]
		}
		if !ok {
			return nil, false
		}
		var m map[string]json.RawMessage
		if json.Unmarshal(row, &m) != nil {
			return nil, false
		}
		m["target"] = p.targets[i] // echo the user's own target object
		b, _ := json.Marshal(m)
		out = append(out, b)
	}
	obj := map[string]json.RawMessage{}
	obj["rows"], _ = json.Marshal(out)
	// The page needs signed_input to render. Ahrefs' own signature only covers the list it answered
	// (Export would then hold just those rows), so merged answers carry our self-describing blob;
	// the export request is answered locally (ahrefs_batch_export.go) and never reaches Ahrefs.
	obj["signed_input"] = baLocalBlob(p.targets, p.envelope["filter"])
	b, err := json.Marshal([]any{"Ok", obj})
	return bytes.TrimSpace(b), err == nil
}

// baMergeResponse: official answered only the missing targets; rebuild the full answer.
func (p *baPlan) mergeResponse(body []byte) ([]byte, bool) {
	rows, obj, ok := baRows(body)
	if !ok {
		return nil, false
	}
	p.signed = obj["signed_input"]
	official := map[string]json.RawMessage{}
	for _, row := range rows {
		if k, sh := baRowKey(row, p.filter); k != "" {
			official[k] = row
			baSaveRow(k, sh, row, p.signed)
		}
	}
	return p.assemble(official)
}

func baNote(hit, miss int, kind string) {
	baRowsHit.Add(int64(hit))
	baRowsMiss.Add(int64(miss))
	switch kind {
	case "full":
		baReqFull.Add(1)
	case "part":
		baReqPart.Add(1)
	default:
		baReqCold.Add(1)
	}
	log.Printf("[BATCH-ROWS] %s: %d rows from cache, %d from Ahrefs", strings.ToUpper(kind), hit, miss)
}
