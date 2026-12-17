package main

// Batch Analysis has its own export (our replacement for Ahrefs' button, see ahrefs_export_free.go). Looking at
// a batch costs 1 credit (the baTable call). The download uses the export limits like every other export: the
// data rows in the file are added to the weekly and the daily export numbers, and it is refused when the file
// would pass either limit. Every other free export stays free.

import (
	"fmt"
	"net/http"
)

// tmBatchExportHit is the export bill for one Batch Analysis download (amount is filled in once the file exists),
// or false for any other request.
func tmBatchExportHit(r *http.Request, body []byte) (ahrefsLimitHit, bool) {
	if r.Method != http.MethodPost || r.URL.Query().Get("src") != "/v4/baTable" {
		return ahrefsLimitHit{}, false
	}
	hit := ahrefsLimitHit{key: "exports", label: "Exports", action: "Batch export", target: "/v4/baTable", reset: 7, family: "export-csv", isExport: true}
	hit.target = ahrefsUsageLabel(r, body, hit.action)
	return hit, true
}

// tmBatchExportRefusal is "" when a file of rows data rows fits the user's weekly and daily export limits.
func tmBatchExportRefusal(user, host string, hit ahrefsLimitHit, rows int) string {
	if user == "" || rows < 1 {
		return ""
	}
	if view, _, found := ahrefsMeterViewOnHost(user, host, hit.key, 1000, hit.reset); found && view.limit > 0 && view.used+rows > view.limit {
		return fmt.Sprintf("Export limit reached: this file has %d rows and you have %d of %d rows left this week.", rows, max(view.limit-view.used, 0), view.limit)
	}
	return ahrefsDailyExportMsg(user, host, rows)
}
