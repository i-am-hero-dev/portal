package views

import (
	"fmt"
	"strings"

	"iamhero.dev/internal/task/model"
)

// RunCell is one slot of the last-24-runs strip (.t-hb): its colour class and
// a title for the tooltip / screen reader ("12:04 · pass · 200").
type RunCell struct {
	Class string
	Title string
}

// checkRuns lays the check's stored history out as HistoryRuns slots, oldest
// first; slots before the first run stay empty (grey), so the strip always has
// the same width and the newest run is always at the right end.
func checkRuns(c *model.ProdCheck) []RunCell {
	if len(c.History) == 0 {
		return nil
	}
	out := make([]RunCell, model.HistoryRuns)
	pad := model.HistoryRuns - len(c.History)
	for i, r := range c.History {
		cell := RunCell{Class: "bad", Title: r.At.Format("01-02 15:04") + " · fail · " + httpStatusLabel(r.Status)}
		if r.Pass {
			cell = RunCell{Class: "on", Title: r.At.Format("01-02 15:04") + " · pass · " + httpStatusLabel(r.Status)}
		}
		out[pad+i] = cell
	}
	return out
}

// responseMeta is "1.2 KB · 84 ms · application/json"; parts that were not
// stored are left out (checks from before HERO-239 have none).
func responseMeta(c *model.ProdCheck) string {
	var parts []string
	if c.Bytes > 0 {
		parts = append(parts, byteSize(c.Bytes))
	}
	if c.DurationMs > 0 {
		parts = append(parts, fmt.Sprintf("%d ms", c.DurationMs))
	}
	if ct := strings.TrimSpace(strings.SplitN(c.ContentType, ";", 2)[0]); ct != "" {
		parts = append(parts, ct)
	}
	return strings.Join(parts, " · ")
}

// byteSize prints a byte count the way the exchange block shows it.
func byteSize(n int) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// runsLabel is the strip for a screen reader, which cannot see the colours
// or the per-slot titles: "last 24 runs, oldest first: 20 pass, 2 fail".
func runsLabel(runs []RunCell) string {
	pass, fail := 0, 0
	for _, r := range runs {
		switch r.Class {
		case "on":
			pass++
		case "bad":
			fail++
		}
	}
	return fmt.Sprintf("last %s, oldest first: %d pass, %d fail", plural(pass+fail, "run"), pass, fail)
}
