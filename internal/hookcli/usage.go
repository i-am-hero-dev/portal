package hookcli

import (
	"encoding/json"
	"sort"
)

// maxUsage caps the usage entries of one upload (one per model answer). It is
// far above a real session (a long day is ~1500) and keeps the body small: an
// entry is ~150 bytes, so the cap is ~1.5 MB of the 7 MB body.
const maxUsage = 10000

// num reads a JSON number field as an int64; a missing, negative or odd
// value is 0. Records are decoded with UseNumber (decodeObject), so numbers
// arrive as json.Number; float64 is accepted too for any other decoder.
func num(m map[string]any, key string) int64 {
	var n int64
	switch v := m[key].(type) {
	case json.Number:
		i, err := v.Int64()
		if err != nil {
			return 0
		}
		n = i
	case float64:
		n = int64(v)
	}
	return max(n, 0)
}

// usageOf returns one entry per model answer: its time, model and token
// counts. Claude Code writes an answer once per content block, every copy
// with the same message.id and usage, so each id is kept once (the last copy
// wins). Only numbers and the model name leave the machine, never text.
func usageOf(records []map[string]any) []map[string]any {
	byID := map[string]map[string]any{}
	var order []string
	for _, o := range records {
		ts, _ := o["timestamp"].(string)
		msg, _ := o["message"].(map[string]any)
		u, _ := msg["usage"].(map[string]any)
		id, _ := msg["id"].(string)
		if o["type"] != "assistant" || ts == "" || u == nil || id == "" {
			continue
		}
		model, _ := msg["model"].(string)
		if model == "<synthetic>" {
			continue // a local error message, no model call
		}
		e := map[string]any{
			"at": ts, "model": model,
			"in": num(u, "input_tokens"), "out": num(u, "output_tokens"),
			"cache_read": num(u, "cache_read_input_tokens"),
		}
		cc, _ := u["cache_creation"].(map[string]any)
		w5, w1h := num(cc, "ephemeral_5m_input_tokens"), num(cc, "ephemeral_1h_input_tokens")
		if cc == nil {
			w5 = num(u, "cache_creation_input_tokens") // older files: no split, 5m is the default
		}
		e["cache_5m"], e["cache_1h"] = w5, w1h
		if u["speed"] == "fast" {
			e["fast"] = true
		}
		if o["isSidechain"] == true {
			e["sidechain"] = true
		}
		if _, ok := byID[id]; !ok {
			order = append(order, id)
		}
		byID[id] = e
	}
	out := make([]map[string]any, 0, len(order))
	for _, id := range order {
		out = append(out, byID[id])
	}
	return out
}

// buildUsage reads the usage of all files in time order, the newest
// maxUsage; dropped counts the older answers left out, so the hub knows the
// usage before the first entry is not complete.
func buildUsage(files []string) (usage []map[string]any, dropped int) {
	var out []map[string]any
	for _, f := range files {
		out = append(out, usageOf(readRecords(f))...)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i]["at"].(string) < out[j]["at"].(string) })
	if len(out) > maxUsage {
		dropped = len(out) - maxUsage
		out = out[dropped:]
	}
	return out, dropped
}
