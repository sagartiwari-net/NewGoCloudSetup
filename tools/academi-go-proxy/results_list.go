package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"time"
)

// The site's own "Check Results" and "Humanizer Results" pages list every paper of the shared login.
// They are shown as they are, with the other customers' rows taken out of both the ready-made table
// and the page data. Anything that does not look as expected is refused, never shown unfiltered.

var (
	flightPush = regexp.MustCompile(`(?s)self\.__next_f\.push\((\[1,".*?"\])\)</script>`)
	itemArray  = regexp.MustCompile(`"[A-Za-z]+":\[\{"id":"`)
	listOpener = regexp.MustCompile(`\["\$","\$L[0-9a-f]+",null,\{$`)
	tableRow   = regexp.MustCompile(`(?s)<tr[ >].*?</tr>`)
	tableBody  = regexp.MustCompile(`(?s)(<tbody[^>]*>)(.*?)(</tbody>)`)
	tableCard  = regexp.MustCompile(`(?s)<div class="mt-\d+ overflow-hidden rounded-2xl bg-white ring-1 ring-line">.*?</table></div></div>`)
)

const (
	emptyBox   = "mt-8 rounded-2xl bg-white px-6 py-16 text-center ring-1 ring-line"
	emptyTitle = "font-display text-lg font-semibold text-foreground"
	emptyText  = "mx-auto mt-2 max-w-sm text-sm text-muted"
	emptyHead  = "No results yet"
	emptyBody  = "Your results will appear here once they are ready."
	emptyHTML  = `<div class="` + emptyBox + `"><p class="` + emptyTitle + `">` + emptyHead + `</p><p class="` + emptyText + `">` + emptyBody + `</p></div>`
	emptyData  = `["$","div",null,{"className":"` + emptyBox + `","children":[["$","p",null,{"className":"` + emptyTitle + `","children":"` + emptyHead +
		`"}],["$","p",null,{"className":"` + emptyText + `","children":"` + emptyBody + `"}]]}]`
)

func resultsKind(path string) string {
	switch strings.TrimSuffix(path, "/") {
	case "/dashboard/checks":
		return "check"
	case "/dashboard/humanizations":
		return "humanize"
	}
	return ""
}

// onlyOwnRows works on a full page (html) or on the data the site loads when moving between pages.
func onlyOwnRows(body []byte, html bool, owner, kind string) ([]byte, bool) {
	data := string(body)
	var pushes [][]int
	if html {
		var all strings.Builder
		pushes = flightPush.FindAllSubmatchIndex(body, -1)
		for _, m := range pushes {
			var part []any
			if json.Unmarshal(body[m[2]:m[3]], &part) != nil || len(part) != 2 {
				return nil, false
			}
			s, _ := part[1].(string)
			all.WriteString(s)
		}
		data = all.String()
	}
	data, kept, ok := filterItems(data, owner, kind)
	if !ok {
		return nil, false
	}
	out := []byte(data)
	if html {
		if out, ok = filterTable(body, pushes, data, kept); !ok {
			return nil, false
		}
	}
	return out, !mentionsOthers(out, owner)
}

// filterItems returns the data without other customers' items, and which of the listed items stayed.
func filterItems(data, owner, kind string) (string, []bool, bool) {
	at := itemArray.FindStringIndex(data)
	if at == nil {
		return data, nil, true
	}
	open := at[0] + strings.IndexByte(data[at[0]:], '[')
	var items []json.RawMessage
	dec := json.NewDecoder(strings.NewReader(data[open:]))
	if dec.Decode(&items) != nil {
		return "", nil, false
	}
	end := open + int(dec.InputOffset())
	if itemArray.MatchString(data[end:]) {
		return "", nil, false // a second list is not known here
	}
	own, kept := ownItems(items, owner, kind)
	if len(own) > 0 {
		list, err := json.Marshal(own)
		if err != nil {
			return "", nil, false
		}
		return data[:open] + string(list) + data[end:], kept, true
	}
	start := listOpener.FindStringIndex(data[:at[0]])
	if start == nil {
		return data[:open] + "[]" + data[end:], kept, true
	}
	var element json.RawMessage
	dec = json.NewDecoder(strings.NewReader(data[start[0]:]))
	if dec.Decode(&element) != nil {
		return "", nil, false
	}
	return data[:start[0]] + emptyData + data[start[0]+int(dec.InputOffset()):], kept, true
}

func filterTable(body []byte, pushes [][]int, data string, kept []bool) ([]byte, bool) {
	encoded, err := json.Marshal([]any{1, data})
	if err != nil {
		return nil, false
	}
	var b bytes.Buffer
	last := 0
	for i, m := range pushes {
		b.Write(body[last:m[2]])
		if i == 0 {
			b.Write(encoded)
		} else {
			b.WriteString(`[1,""]`)
		}
		last = m[3]
	}
	b.Write(body[last:])
	page := b.Bytes()

	table := tableBody.FindSubmatchIndex(page)
	if table == nil {
		return page, kept == nil // a list without a table is a layout not known here
	}
	rows := tableRow.FindAll(page[table[4]:table[5]], -1)
	if kept == nil && len(rows) > 0 {
		return nil, false
	}
	var own []byte
	if len(rows) == len(kept) {
		for i, row := range rows {
			if kept[i] {
				own = append(own, row...)
			}
		}
	}
	if len(own) == 0 && strings.Contains(data, emptyHead) {
		if card := tableCard.FindIndex(page); card != nil && card[0] < table[0] && card[1] >= table[1] {
			return bytes.Join([][]byte{page[:card[0]], page[card[1]:]}, []byte(emptyHTML)), true
		}
	}
	return bytes.Join([][]byte{page[:table[4]], page[table[5]:]}, own), true
}

type listedItem struct {
	ID        string `json:"id"`
	CreatedAt string `json:"createdAt"`
}

// ownItems also remembers every listed row, because the site may leave old papers off its list once
// the shared login has many. A customer's paper older than the last listed one is added back.
func ownItems(items []json.RawMessage, owner, kind string) ([]json.RawMessage, []bool) {
	ownersMu.Lock()
	defer ownersMu.Unlock()
	kept := make([]bool, len(items))
	listed := map[string]bool{}
	oldest, changed := "", false
	var own []json.RawMessage
	for i, raw := range items {
		var it listedItem
		_ = json.Unmarshal(raw, &it)
		listed[it.ID] = true
		if it.CreatedAt != "" && (oldest == "" || it.CreatedAt < oldest) {
			oldest = it.CreatedAt
		}
		o, known := owners[it.ID]
		if !known {
			continue
		}
		if !bytes.Equal(o.Row, raw) {
			o.Row = raw
			owners[it.ID] = o
			changed = true
		}
		if o.Owner == owner {
			kept[i] = true
			own = append(own, raw)
		}
	}
	if changed {
		saveOwners()
	}
	last, err := time.Parse(time.RFC3339, oldest)
	if err != nil {
		return own, kept
	}
	var older []owned
	for id, o := range owners {
		if o.Owner == owner && o.Kind == kind && len(o.Row) > 0 && !listed[id] && o.At < last.Unix() {
			older = append(older, o)
		}
	}
	sort.Slice(older, func(i, j int) bool { return older[i].At > older[j].At })
	for _, o := range older {
		own = append(own, o.Row)
	}
	return own, kept
}

func mentionsOthers(page []byte, owner string) bool {
	ownersMu.Lock()
	defer ownersMu.Unlock()
	for id, o := range owners {
		if o.Owner != owner && len(id) > 8 && bytes.Contains(page, []byte(id)) {
			return true
		}
	}
	return false
}
