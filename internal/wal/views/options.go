package views

import "iamhero.dev/internal/wal/model"

// kindOptions lists the kinds the filter offers.
func kindOptions() []string {
	out := make([]string, 0, len(model.Kinds))
	for _, k := range model.Kinds {
		out = append(out, string(k))
	}
	return out
}
