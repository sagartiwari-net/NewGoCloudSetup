package main

// Every Ahrefs account has its own saved view settings ("compare with", volume mode, chart range).
// The page puts them into its report requests, so two users on different accounts asked for the same
// domain with a different body and never shared a cached report. All users are therefore given one
// fixed set of view settings. A change made on the page still works until the page is reloaded.

import "encoding/json"

const tmSeSettingsPath = "/v4/tkGetSeSettings"

var tmViewSettings = map[string]string{
	"historyMode":                  `"Live"`,
	"keywordDataSource":            `"CountryWithMostKeywords"`,
	"backlinksAggregation":         `"OneLinkPerDomain"`,
	"backlinksHistory":             `"Last6Months"`,
	"overviewHighlightChanges":     `"Last7Days"`,
	"overviewChartGranularity":     `"daily"`,
	"overviewChartTimeFrame":       `"year"`,
	"overviewVolumeMode":           `"average"`,
	"orgKeywordsCompare":           `"prevWeek"`,
	"orgKeywordsVolumeMode":        `"average"`,
	"orgKeywordsGroupBy":           `"global"`,
	"orgKeywordsChartGranularity":  `"monthly"`,
	"orgKeywordsChartTimeFrame":    `"month3"`,
	"orgPositionsChartGranularity": `"monthly"`,
	"orgPositionsChartTimeFrame":   `"year"`,
	"orgCompetitorsCompare":        `"dontCompare"`,
	"topPagesCompare":              `"dontCompare"`,
	"topPagesVolumeMode":           `"average"`,
	"topPagesSerpTitle":            `false`,
}

// tmSameViewSettings rewrites the settings answer. Anything it does not recognise is left untouched.
func tmSameViewSettings(body []byte) ([]byte, bool) {
	var top map[string]json.RawMessage
	var wrapped []json.RawMessage // ["Ok", {...}]
	if json.Unmarshal(body, &top) != nil {
		if json.Unmarshal(body, &wrapped) != nil || len(wrapped) != 2 || json.Unmarshal(wrapped[1], &top) != nil {
			return body, false
		}
	}
	var st map[string]json.RawMessage
	if json.Unmarshal(top["settings"], &st) != nil || st == nil {
		return body, false
	}
	for k, v := range tmViewSettings {
		st[k] = json.RawMessage(v)
	}
	b, err := json.Marshal(st)
	if err != nil {
		return body, false
	}
	top["settings"] = b
	out, err := json.Marshal(top)
	if err != nil {
		return body, false
	}
	if wrapped != nil {
		wrapped[1] = out
		if out, err = json.Marshal(wrapped); err != nil {
			return body, false
		}
	}
	return out, true
}
