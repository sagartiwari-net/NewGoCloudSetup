package main

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// poolProxy is one Proxy Manager entry an Auto-Pool account may use.
type poolProxy struct {
	ID       int
	Name     string
	Endpoint string // normalized URL, login included: never sent to the page
	Active   bool
}

// label is what the page shows: the name and the host, without the login.
func (p poolProxy) label() string {
	host := ""
	if u, err := url.Parse(p.Endpoint); err == nil {
		host = u.Host
	}
	name := strings.TrimSpace(p.Name)
	switch {
	case name == "" && host == "":
		return "Proxy #" + strconv.Itoa(p.ID)
	case name == "":
		return host
	case host == "" || strings.Contains(name, host):
		return name
	}
	return name + " (" + host + ")"
}

// poolProxiesFor lists the proxies that op may give an account of this website.
// A reseller only ever gets the proxies they added. The master gets the
// proxies of whoever owns the website, so one reseller's proxy never ends up
// on another one's site.
func (s *server) poolProxiesFor(op operator, websiteID int) ([]poolProxy, error) {
	const cols = `SELECT p.id, p.name, p.proxy_type, p.endpoint, p.status FROM proxies p WHERE `
	where, args := `p.operator_id=?`, []any{op.ID}
	if op.Role == "master" {
		var sellers int
		if err := s.db.QueryRow(`SELECT COUNT(*) FROM operator_websites ow JOIN operators o ON o.id=ow.operator_id
			WHERE ow.website_id=? AND LOWER(o.role)<>'master'`, websiteID).Scan(&sellers); err != nil {
			return nil, err
		}
		if sellers > 0 {
			where = `p.operator_id IN (SELECT ow.operator_id FROM operator_websites ow JOIN operators o ON o.id=ow.operator_id
				WHERE ow.website_id=? AND LOWER(o.role)<>'master')`
			args = []any{websiteID}
		} else {
			where = `(p.operator_id=0 OR p.operator_id IN (SELECT id FROM operators WHERE LOWER(role)='master'))`
			args = nil
		}
	}
	rows, err := s.db.Query(cols+where+` ORDER BY p.id ASC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []poolProxy{}
	for rows.Next() {
		var p poolProxy
		var kind, endpoint, status string
		if err := rows.Scan(&p.ID, &p.Name, &kind, &endpoint, &status); err != nil {
			return nil, err
		}
		p.Endpoint = normalizeProxyURL(kind, endpoint)
		p.Active = strings.EqualFold(strings.TrimSpace(status), "active")
		if p.Endpoint != "" {
			out = append(out, p)
		}
	}
	return out, rows.Err()
}

// poolProxyEndpoint turns a chosen proxy id into its endpoint. 0 means none.
// On a refusal it writes the error itself.
func (s *server) poolProxyEndpoint(w http.ResponseWriter, op operator, websiteID, proxyID int) (string, bool) {
	if proxyID == 0 {
		return "", true
	}
	list, err := s.poolProxiesFor(op, websiteID)
	if err != nil {
		writeErr(w, 500, err.Error())
		return "", false
	}
	for _, p := range list {
		if p.ID != proxyID {
			continue
		}
		if !p.Active {
			writeErr(w, 400, "This proxy is not active. Turn it on in Proxy Manager or choose another one")
			return "", false
		}
		return p.Endpoint, true
	}
	writeErr(w, 403, "This proxy does not belong to this website's owner")
	return "", false
}

func poolProxyChoices(list []poolProxy) []map[string]any {
	out := []map[string]any{}
	for _, p := range list {
		if p.Active {
			out = append(out, map[string]any{"id": p.ID, "label": p.label()})
		}
	}
	return out
}

// describePoolProxy says which proxy a saved endpoint is. An endpoint that is
// not in the list is reported as such, without showing its address or login.
func describePoolProxy(list []poolProxy, endpoint string) (int, string) {
	want := normalizeProxyURL("", endpoint)
	if want == "" {
		return 0, ""
	}
	found := -1
	for i, p := range list {
		if p.Endpoint == want && (found < 0 || (p.Active && !list[found].Active)) {
			found = i
		}
	}
	if found < 0 {
		return -1, "Other proxy (not in this list)"
	}
	if !list[found].Active {
		return list[found].ID, list[found].label() + ", turned off"
	}
	return list[found].ID, list[found].label()
}

func (s *server) setAccountPoolProxy(w http.ResponseWriter, r *http.Request) {
	op, ok := s.auth(w, r)
	if !ok {
		return
	}
	var body struct {
		ProxyID *int `json:"proxy_id"`
	}
	if err := readBody(r, &body); err != nil || body.ProxyID == nil {
		writeErr(w, 400, "proxy_id is required")
		return
	}
	id, _ := strconv.Atoi(r.PathValue("id"))
	where, args := s.poolScopeWhere(op, "")
	var websiteID int
	if s.db.QueryRow(`SELECT website_id FROM account_pool WHERE id=? AND `+where, append([]any{id}, args...)...).Scan(&websiteID) != nil {
		writeErr(w, 404, "Account not found")
		return
	}
	endpoint, ok := s.poolProxyEndpoint(w, op, websiteID, *body.ProxyID)
	if !ok {
		return
	}
	if _, err := s.db.Exec(`UPDATE account_pool SET proxy=? WHERE id=?`, endpoint, id); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true})
}

// movePoolProxy keeps Auto-Pool accounts on a proxy whose address was edited in
// Proxy Manager. Only websites of that proxy's owner are touched.
func (s *server) movePoolProxy(ownerID int, oldEndpoint, newEndpoint string) {
	if oldEndpoint == "" || newEndpoint == "" || oldEndpoint == newEndpoint {
		return
	}
	sellers := `SELECT ow.website_id FROM operator_websites ow JOIN operators o ON o.id=ow.operator_id WHERE LOWER(o.role)<>'master'`
	var role string
	_ = s.db.QueryRow(`SELECT LOWER(role) FROM operators WHERE id=?`, ownerID).Scan(&role)
	if ownerID == 0 || role == "master" {
		_, _ = s.db.Exec(`UPDATE account_pool SET proxy=? WHERE proxy=? AND website_id NOT IN (`+sellers+`)`, newEndpoint, oldEndpoint)
		return
	}
	_, _ = s.db.Exec(`UPDATE account_pool SET proxy=? WHERE proxy=? AND website_id IN (`+sellers+` AND o.id=?)`, newEndpoint, oldEndpoint, ownerID)
}
