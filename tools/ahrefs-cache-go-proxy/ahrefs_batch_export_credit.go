package main

// Batch Analysis has its own export (our replacement for Ahrefs' button, see ahrefs_export_free.go). It does
// not use the export rows limit; it costs the user 1 credit per download, and is refused when the user has no
// credits left or has used the per-minute cap. Every other free export stays free.

import (
	"fmt"
	"net/http"
)

const batchExportCredits = 1

// tmBatchExportHit is the credit bill for one Batch Analysis export, or false for any other request.
func tmBatchExportHit(r *http.Request, body []byte) (ahrefsLimitHit, bool) {
	if r.Method != http.MethodPost || r.URL.Query().Get("src") != "/v4/baTable" {
		return ahrefsLimitHit{}, false
	}
	hit := ahrefsLimitHit{key: "credits", label: "Credits", action: "Batch export", target: "/v4/baTable", amount: batchExportCredits, reset: 1, family: "ba-export"}
	hit.target = ahrefsUsageLabel(r, body, hit.action)
	return hit, true
}

// tmBatchExportRefusal is "" when the user may export, otherwise the text to show.
func tmBatchExportRefusal(user, host string, hit ahrefsLimitHit) string {
	if user == "" {
		return ""
	}
	if view, _, found := ahrefsMeterViewOnHost(user, host, hit.key, 30, hit.reset); found && view.limit > 0 && view.used+hit.amount > view.limit {
		return fmt.Sprintf("Daily credit limit reached (%d / %d). Batch export needs %d credit. It resets at midnight.", view.used, view.limit, hit.amount)
	}
	if msg, _, _ := ahrefsMinuteBlockMsg(user, host, hit.amount); msg != "" {
		return msg
	}
	return ""
}
