package main

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
)

var nextFlightPush = regexp.MustCompile(`self\.__next_f\.push\(\[1,("(?:[^"\\]|\\.)*")\]\)`)

// rewriteNextFlightText applies rewrite to the text rows (`id:T<hex bytes>,<text>`) of the
// Next.js page data and updates their byte length. A stale length makes React misread the
// rest of the data, and the page then stays on its loading skeleton without any error.
// The rewrite must be idempotent, because the whole page is rewritten again afterwards.
func rewriteNextFlightText(html []byte, rewrite func([]byte) []byte) []byte {
	pushes := nextFlightPush.FindAllSubmatchIndex(html, -1)
	if len(pushes) == 0 || bytes.Contains(html, []byte("self.__next_f.push([3,")) {
		return html
	}
	var data []byte
	for _, m := range pushes {
		var part string
		if json.Unmarshal(html[m[2]:m[3]], &part) != nil {
			return html
		}
		data = append(data, part...)
	}

	fixed, ok := rewriteFlightTextRows(data, rewrite)
	if !ok || bytes.Equal(fixed, data) {
		return html
	}
	// A text row can span several pushes, so the first push carries everything.
	all, err := json.Marshal(string(fixed))
	if err != nil {
		return html
	}
	out := make([]byte, 0, len(html)+len(all)-len(data))
	last := 0
	for i, m := range pushes {
		out = append(out, html[last:m[2]]...)
		if i == 0 {
			out = append(out, all...)
		} else {
			out = append(out, `""`...)
		}
		last = m[3]
	}
	return append(out, html[last:]...)
}

func rewriteFlightTextRows(data []byte, rewrite func([]byte) []byte) ([]byte, bool) {
	out := make([]byte, 0, len(data))
	for len(data) > 0 {
		colon := bytes.IndexByte(data, ':')
		if colon < 0 {
			return nil, false
		}
		if colon+1 < len(data) && data[colon+1] == 'T' {
			comma := bytes.IndexByte(data[colon:], ',')
			if comma < 0 {
				return nil, false
			}
			start := colon + comma + 1
			size, err := strconv.ParseUint(string(data[colon+2:start-1]), 16, 31)
			if err != nil || start+int(size) > len(data) {
				return nil, false
			}
			end := start + int(size)
			text := rewrite(data[start:end])
			out = append(out, data[:colon+2]...)
			out = strconv.AppendInt(out, int64(len(text)), 16)
			out = append(out, ',')
			out = append(out, text...)
			data = data[end:]
			continue
		}
		end := bytes.IndexByte(data, '\n') + 1
		if end == 0 {
			end = len(data)
		}
		out = append(out, data[:end]...)
		data = data[end:]
	}
	return out, true
}
