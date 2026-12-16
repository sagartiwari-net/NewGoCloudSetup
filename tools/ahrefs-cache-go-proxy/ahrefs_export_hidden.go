package main

// Hidden columns for the free export. The page's hiddenColumns= value ("A||B") is applied to the full CSV
// the converter builds: tmHiddenCols maps, per report path, each column id to the official CSV headers it
// removes (learnt from the official export, id by id). An id that is not in the table refuses the export.
// The official export ignores some ids (e.g. GlobalPaidTraffic), those map to no headers.

import (
	"bytes"
	"encoding/csv"
	"strings"
)

// report path -> hidden column id -> CSV headers removed
var tmHiddenCols = map[string]map[string][]string{}

// tmHiddenApply drops the headers behind the hidden ids from a UTF-8 CSV and returns the records.
func tmHiddenApply(path, hidden string, csvUTF8 []byte) ([][]string, bool) {
	r := csv.NewReader(bytes.NewReader(csvUTF8))
	r.FieldsPerRecord = -1
	recs, err := r.ReadAll()
	if err != nil || len(recs) == 0 {
		return nil, false
	}
	table := tmHiddenCols[path]
	_, ignoresAll := table["*"] // the official export of this report takes no hiddenColumns at all: CSV is always full
	drop := map[string]bool{}
	for _, id := range strings.Split(hidden, "||") {
		if id == "" {
			continue
		}
		hs, known := table[id]
		if !known && !ignoresAll {
			return nil, false
		}
		for _, h := range hs {
			drop[h] = true
		}
	}
	keep := []int{}
	for i, h := range recs[0] {
		if !drop[h] {
			keep = append(keep, i)
		}
	}
	out := make([][]string, len(recs))
	for ri, rec := range recs {
		if len(rec) != len(recs[0]) {
			return nil, false
		}
		row := make([]string, len(keep))
		for j, i := range keep {
			row[j] = rec[i]
		}
		out[ri] = row
	}
	return out, true
}
