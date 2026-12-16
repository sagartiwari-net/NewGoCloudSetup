package main

// Generated from hidden_cols.json by tools/add_hidden.py. Do not edit by hand.

func init() {
	tmHiddenCols = map[string]map[string][]string{
		"/v4/seAnchors": {
			"*": {},
		},
		"/v4/seAuthors": {
			"*": {},
		},
		"/v4/seBacklinks": {
			"*": {},
		},
		"/v4/seBrokenBacklinks": {
			"*": {},
		},
		"/v4/seCrawledPagesList": {
			"*": {},
		},
		"/v4/seGetAds": {
			"*": {},
		},
		"/v4/seGetOrganicCompetitors": {
			"*": {},
		},
		"/v4/seGetOrganicKeywords": {
			"AllIntents":           {},
			"CPC":                  {"CPC"},
			"Entities":             {"Entities"},
			"GlobalOrganicTraffic": {},
			"GlobalPaidTraffic":    {},
			"GlobalVolume":         {"Volume"},
			"KD":                   {"KD"},
			"Languages":            {"Language"},
			"LastUpdated":          {"Updated"},
			"Lists":                {"Lists"},
			"Locations":            {"Locations"},
			"OrganicTraffic":       {"Organic traffic"},
			"OtherIntents":         {"Branded", "Local"},
			"PaidTraffic":          {"Paid traffic"},
			"Position":             {"Current position"},
			"PositionAverage":      {"Average position"},
			"PositionHistory":      {},
			"SERP":                 {},
			"SF":                   {"SERP features"},
			"TopCountry":           {"Top location", "Top location code"},
			"TopTraffic":           {"Top location's traffic"},
			"TopVolume":            {"Top location's volume"},
			"URL":                  {"Current position kind", "Current URL"},
			"UserIntents":          {"Navigational", "Informational", "Commercial", "Transactional"},
			"Volume":               {"Volume"},
		},
		"/v4/seGetOrganicPositions": {
			"AllIntents":      {},
			"CPC":             {"CPC"},
			"Entities":        {"Entities"},
			"KD":              {"KD"},
			"Languages":       {"Language"},
			"LastUpdated":     {"Previous date", "Current date"},
			"Lists":           {"Lists"},
			"OrganicTraffic":  {"Previous organic traffic", "Current organic traffic", "Organic traffic change"},
			"OtherIntents":    {"Branded", "Local"},
			"Position":        {},
			"PositionHistory": {},
			"SERP":            {},
			"SF":              {"SERP features"},
			"URL":             {},
			"UserIntents":     {"Navigational", "Informational", "Commercial", "Transactional"},
			"Volume":          {"Volume"},
		},
		"/v4/seGetPaidKeywordsV2": {
			"Ad":              {"Previous ad title", "Current ad title", "Previous ad display URL", "Current ad display URL", "Previous ad description", "Current ad description"},
			"CPC":             {"CPC"},
			"KD":              {"KD"},
			"LastUpdated":     {"Previous date", "Current date"},
			"OrganicPosition": {"Current organic position", "Current organic URL inside", "Previous organic position", "Previous organic URL inside"},
			"OrganicTraffic":  {"Previous organic traffic", "Current organic traffic", "Organic traffic change"},
			"PaidPosition":    {"Previous ad block", "Previous ad position", "Current ad block", "Current ad position"},
			"PaidTraffic":     {"Previous paid traffic", "Current paid traffic", "Paid traffic change"},
			"PositionHistory": {},
			"SERP":            {},
			"SF":              {"SERP features"},
			"TrafficRatio":    {},
			"URL":             {"Previous URL", "Current URL"},
			"Volume":          {"Volume"},
		},
		"/v4/seGetTopPages": {
			"AICitationsAll":               {"AI responses: All platforms"},
			"AICitationsChatgpt":           {},
			"AICitationsCopilot":           {},
			"AICitationsGemini":            {},
			"AICitationsGoogleAiMode":      {},
			"AICitationsGoogleAiOverviews": {},
			"AICitationsPerplexity":        {},
			"AIContentLevel":               {},
			"ContentChanges":               {},
			"Inspect":                      {},
			"Keywords":                     {"Previous # of keywords", "Current # of keywords", "Keywords change"},
			"PageType":                     {"Page type"},
			"Position":                     {"Previous top keyword: Position", "Current top keyword: Position", "Top keyword: Position change"},
			"RD":                           {"Current referring domains"},
			"Status":                       {"Status"},
			"TopKeyword":                   {"Previous top keyword", "Current top keyword", "Previous top keyword: Country", "Current top keyword: Country"},
			"Traffic":                      {"Previous traffic", "Current traffic", "Traffic change"},
			"UR":                           {"UR"},
			"Value":                        {"Previous traffic value", "Current traffic value", "Traffic value change"},
			"Volume":                       {"Previous top keyword: Volume", "Current top keyword: Volume"},
		},
		"/v4/seGetTopPagesByLinks": {
			"*": {},
		},
		"/v4/seInternalBacklinks": {
			"*": {},
		},
		"/v4/seLinkedAnchors": {
			"*": {},
		},
		"/v4/seLinkedDomains": {
			"*": {},
		},
		"/v4/seLinks": {
			"*": {},
		},
		"/v4/seRefIPs": {
			"*": {},
		},
		"/v4/seRefdomains": {
			"*": {},
		},
	}
}
