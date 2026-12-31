package main

import (
	"encoding/json"
	"html"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Who made which check, file or rewrite. Kept on disk so results still open after a restart.

const ownersFile = "owners.json"
const ownersKeep = 90 * 24 * time.Hour

type owned struct {
	Owner string          `json:"o"`
	At    int64           `json:"t"`
	Kind  string          `json:"k,omitempty"` // "check" or "humanize" once there is a result page
	Name  string          `json:"n,omitempty"`
	Row   json.RawMessage `json:"r,omitempty"` // as last seen on the site's list
}

var (
	ownersMu sync.Mutex
	owners   = map[string]owned{}
)

func ownerKey(website int, user string) string {
	return strconv.Itoa(website) + "/" + strings.ToLower(strings.TrimSpace(user))
}

func loadOwners() {
	b, err := os.ReadFile(ownersFile)
	if os.IsNotExist(err) {
		return
	}
	ownersMu.Lock()
	defer ownersMu.Unlock()
	if err == nil {
		err = json.Unmarshal(b, &owners)
	}
	if err != nil || owners == nil {
		log.Printf("[PRIVATE] %s unreadable: %v", ownersFile, err)
		owners = map[string]owned{}
	}
}

func setOwner(id, owner, kind, name string) {
	if id == "" {
		return
	}
	ownersMu.Lock()
	defer ownersMu.Unlock()
	was, known := owners[id]
	if known && (was.Owner != owner || (kind == "" && name == "")) {
		return
	}
	if kind == "" {
		kind = was.Kind
	}
	if name == "" {
		name = was.Name
	}
	now := time.Now()
	for k, v := range owners {
		if now.Sub(time.Unix(v.At, 0)) > ownersKeep {
			delete(owners, k)
		}
	}
	at := now.Unix()
	if known {
		at = was.At
	}
	owners[id] = owned{owner, at, kind, name, was.Row}
	saveOwners()
}

func saveOwners() {
	b, err := json.Marshal(owners)
	if err == nil {
		if err = os.WriteFile(ownersFile+".new", b, 0o600); err == nil {
			err = os.Rename(ownersFile+".new", ownersFile)
		}
	}
	if err != nil {
		log.Printf("[PRIVATE] save: %v", err)
	}
}

func isOwner(id, owner string) bool {
	ownersMu.Lock()
	defer ownersMu.Unlock()
	o, ok := owners[id]
	return ok && o.Owner == owner
}

// ownedByOther names an item in the request that this customer did not make. Reading a list
// (no id at all) counts too, since the list holds everyone's papers.
func ownedByOther(owner string, r *http.Request, body []byte) (string, bool) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	var ids []string
	if m := idInPath.FindStringSubmatch(path); m != nil && path != "/api/humanize/upload" {
		ids = append(ids, m[1])
	}
	if strings.HasPrefix(path, "/api/") {
		for _, key := range []string{"id", "checkId", "fileId", "uploadKey"} {
			ids = append(ids, r.URL.Query()[key]...)
		}
		var in map[string]any
		_ = json.Unmarshal(body, &in)
		for _, key := range []string{"id", "checkId", "fileId", "ids", "uploadKey"} {
			switch v := in[key].(type) {
			case string:
				ids = append(ids, v)
			case []any:
				for _, x := range v {
					s, _ := x.(string)
					ids = append(ids, s)
				}
			}
		}
		if len(ids) == 0 && r.Method != http.MethodPost && underPath(path, "/api/checks", "/api/files", "/api/humanize") {
			return "list", false
		}
	}
	for _, id := range ids {
		if !isOwner(id, owner) {
			return id, false
		}
	}
	return "", true
}

// workAccepted: the site took the paper, so it counts against the customer's limit.
func workAccepted(path string, answer []byte) bool {
	var v map[string]any
	if json.Unmarshal(answer, &v) != nil {
		return path == "/api/humanize" && len(answer) > 0
	}
	if v["error"] != nil {
		return false
	}
	return path != "/api/checks" || v["checkId"] != nil
}

// rememberCreated notes the maker of a new item and puts our own address in place of the storage one.
func rememberCreated(owner string, r *http.Request, body, answer []byte) []byte {
	path := strings.TrimSuffix(r.URL.Path, "/")
	var in map[string]any
	_ = json.Unmarshal(body, &in)
	name, _ := in["name"].(string)
	if name == "" {
		name, _ = in["filename"].(string)
	}
	if r.Method == http.MethodPatch && name != "" {
		if m := idInPath.FindStringSubmatch(path); m != nil {
			setOwner(m[1], owner, "", name)
		}
	}
	if r.Method == http.MethodDelete {
		ids, _ := in["ids"].([]any)
		forgetItems(owner, ids)
	}
	if r.Method != http.MethodPost || !underPath(path, "/api/checks", "/api/files", "/api/humanize") {
		return answer
	}
	var v map[string]any
	if json.Unmarshal(answer, &v) != nil {
		return answer
	}
	for _, key := range []string{"id", "checkId", "fileId", "uploadKey"} {
		if id, ok := v[key].(string); ok {
			kind := ""
			if path == "/api/checks" && key == "checkId" {
				kind = "check"
			} else if key == "id" && (path == "/api/humanize" || billedFileCall.MatchString(path)) && !strings.HasSuffix(path, "/similarity") {
				kind = "humanize"
			}
			setOwner(id, owner, kind, name)
		}
	}
	target, _ := v["uploadUrl"].(string)
	if (path != "/api/files" && path != "/api/humanize/upload") || !absoluteUpload(target) {
		return answer
	}
	v["uploadUrl"] = addUpload(target, owner)
	out, err := json.Marshal(v)
	if err != nil {
		return answer
	}
	return out
}

func forgetItems(owner string, ids []any) {
	ownersMu.Lock()
	defer ownersMu.Unlock()
	for _, x := range ids {
		if id, _ := x.(string); owners[id].Owner == owner {
			delete(owners, id)
		}
	}
	saveOwners()
}

// serveMyResults is the plain list for when the site's own page could not be filtered safely.
func serveMyResults(w http.ResponseWriter, panelMode bool, owner string) {
	type row struct {
		id string
		owned
	}
	var rows []row
	ownersMu.Lock()
	for id, o := range owners {
		if o.Owner == owner && o.Kind != "" {
			rows = append(rows, row{id, o})
		}
	}
	ownersMu.Unlock()
	sort.Slice(rows, func(i, j int) bool { return rows[i].At > rows[j].At })
	var list strings.Builder
	ist := time.FixedZone("IST", 19800)
	for _, o := range rows {
		page, label := "/dashboard/checks/", "Check"
		if o.Kind == "humanize" {
			page, label = "/dashboard/humanizations/", "Humanized text"
		}
		name := o.Name
		if name == "" {
			name = "Pasted text"
		}
		list.WriteString(`<li><a href="` + page + html.EscapeString(o.id) + `"><b>` + html.EscapeString(name) + `</b><span>` + label + ", " +
			time.Unix(o.At, 0).In(ist).Format("2 Jan 2006, 3:04 PM") + `</span></a></li>`)
	}
	if len(rows) == 0 {
		list.WriteString(`<li class="none">No results yet. Run a check and it will appear here.</li>`)
	}
	page := []byte(`<!DOCTYPE html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>My results</title><style>
body{margin:0;background:#fafafa;color:#111c2e;font:16px/1.5 system-ui,sans-serif}main{max-width:720px;margin:0 auto;padding:40px 20px}
h1{font-size:28px;margin:18px 0}ul{list-style:none;margin:0;padding:0;background:#fff;border:1px solid #e2e8f0;border-radius:12px}
li+li{border-top:1px solid #e2e8f0}li a{display:block;padding:14px 18px;color:inherit;text-decoration:none}li a:hover,li a:focus-visible{background:#f1f5f9}
b{display:block;overflow-wrap:anywhere}span,.none{color:#526077;font-size:14px}.none{padding:22px 18px}.back{color:#1d4f91}</style></head>
<body><main><a class="back" href="/dashboard">New check</a><h1>My results</h1><ul>` + list.String() + `</ul></main></body></html>`)
	if panelMode {
		page = injectDeviceHTML(page)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = io.WriteString(w, string(page))
}
