package main

import "encoding/json"

// ahrefsCacheMeters: a user of "Ahrefs with cache" always shows every limit that applies, also those with no
// stored row yet (the proxy creates rows only on first use) and the per-minute cap, which is not a tool meter.
func ahrefsCacheMeters(meters []any, websiteDefaults string) []any {
	defaults := map[string]int{}
	_ = json.Unmarshal([]byte(websiteDefaults), &defaults)
	have := map[string]any{}
	for _, m := range meters {
		if row, ok := m.(map[string]any); ok {
			if key, _ := row["key"].(string); key != "" {
				have[key] = row
			}
		}
	}
	all := append(append([]limitDef{}, ahrefsCacheLimits...), limitDef{Key: "per_min_limit", Label: "Per minute"})
	out := make([]any, 0, len(all))
	for _, def := range all {
		if row, ok := have[def.Key]; ok {
			out = append(out, row)
			continue
		}
		limit, ok := defaults[def.Key]
		if !ok {
			limit = -1
		}
		out = append(out, map[string]any{
			"key": def.Key, "label": def.Label, "reset_days": def.ResetDays, "used": 0, "limit": limit, "is_custom": false,
		})
	}
	return out
}
