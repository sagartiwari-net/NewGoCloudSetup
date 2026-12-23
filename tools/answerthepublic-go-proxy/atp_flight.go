package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Next.js puts the page data in self.__next_f.push([1,"..."]) scripts. Joined,
// they form rows, and a long text row carries its length in bytes ("5b:T1a2,").
// Swapping a domain inside such a row without correcting that number makes React
// read the wrong bytes and fail with "Connection closed" (a blank error page).
var atpFlightPushRe = regexp.MustCompile(`self\.__next_f\.push\((\[1,"(?:[^"\\]|\\.)*"\])\)`)

const atpFlightHold = "\x00atp-flight-%d\x00"

// rewriteATPPage runs rewrite over the page. The page data is rewritten row by
// row; if it cannot be read, it is left as it came.
func rewriteATPPage(body []byte, rewrite func([]byte) []byte) []byte {
	var held [][]byte
	body = atpFlightPushRe.ReplaceAllFunc(body, func(m []byte) []byte {
		held = append(held, append([]byte(nil), m...))
		return []byte(fmt.Sprintf(atpFlightHold, len(held)-1))
	})
	if len(held) == 0 {
		return rewrite(body)
	}
	pushes := held
	if !bytes.Contains(body, []byte("self.__next_f.push([3,")) { // binary parts: rows are not plain text
		if out, ok := rewriteATPFlight(held, rewrite); ok {
			pushes = out
		}
	}
	body = rewrite(body)
	for i, push := range pushes {
		body = bytes.Replace(body, []byte(fmt.Sprintf(atpFlightHold, i)), push, 1)
	}
	return body
}

func rewriteATPFlight(pushes [][]byte, rewrite func([]byte) []byte) ([][]byte, bool) {
	var flight []byte
	ends := make([]int, len(pushes))
	for i, push := range pushes {
		var part []json.RawMessage
		var text string
		raw := atpFlightPushRe.FindSubmatch(push)[1]
		if json.Unmarshal(raw, &part) != nil || len(part) != 2 || json.Unmarshal(part[1], &text) != nil {
			return nil, false
		}
		flight = append(flight, text...)
		ends[i] = len(flight)
	}

	// A row is written whole into the push it started in.
	out := make([]bytes.Buffer, len(pushes))
	push := 0
	for pos := 0; pos < len(flight); {
		for pos >= ends[push] {
			push++
		}
		colon := bytes.IndexByte(flight[pos:], ':')
		if colon < 0 || strings.Trim(string(flight[pos:pos+colon]), "0123456789abcdef") != "" {
			return nil, false
		}
		start := pos + colon + 1
		if start < len(flight) && strings.IndexByte("TAOobUSsLlGgMmV", flight[start]) >= 0 {
			comma := bytes.IndexByte(flight[start:], ',')
			if comma < 0 {
				return nil, false
			}
			size, err := strconv.ParseInt(string(flight[start+1:start+comma]), 16, 32)
			from := start + comma + 1
			if err != nil || size < 0 || from+int(size) > len(flight) {
				return nil, false
			}
			data := flight[from : from+int(size)]
			if flight[start] == 'T' {
				data = rewrite(append([]byte(nil), data...))
			}
			out[push].Write(flight[pos : start+1])
			out[push].WriteString(strconv.FormatInt(int64(len(data)), 16) + ",")
			out[push].Write(data)
			pos = from + int(size)
			continue
		}
		end := bytes.IndexByte(flight[start:], '\n')
		if end < 0 {
			return nil, false
		}
		end += start + 1
		out[push].Write(rewrite(append([]byte(nil), flight[pos:end]...)))
		pos = end
	}

	result := make([][]byte, len(pushes))
	for i := range out {
		text, err := json.Marshal(out[i].String()) // escapes <, > and &: safe inside a script
		if err != nil {
			return nil, false
		}
		result[i] = []byte("self.__next_f.push([1," + string(text) + "])")
	}
	return result, true
}
