package runnercli

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// maxListText is about what the list of findings may take in one message, in bytes.
// The search itself knows no limit: what it cuts off would be lost without a word.
const maxListText = 60_000

// shown is a finding as a message has it. MoreCells is how many of its cells stand only
// in the list of the runner and in the reviewer's own answers.
type shown struct {
	finding
	MoreCells int `json:"more_cells,omitempty"`
}

// widths are the ways to show a finding, from the fullest to the shortest: characters
// of a field, and cells (-1 = all).
var widths = []struct{ field, cells int }{{500, -1}, {500, 20}, {200, 10}, {200, 3}}

// at is the finding in width w.
func (f *finding) at(w int) string {
	field, cells := widths[w].field, widths[w].cells
	if cells < 0 || cells > len(f.Cells) {
		cells = len(f.Cells)
	}
	s := shown{MoreCells: len(f.Cells) - cells, finding: finding{ID: f.ID, Severity: f.Severity, RootCause: clip(f.RootCause, field), Where: clip(f.Where, field), Fix: clip(f.Fix, field)}}
	for _, c := range f.Cells[:cells] {
		s.Cells = append(s.Cells, clip(c, field))
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if enc.Encode(&s) != nil {
		return fmt.Sprintf("%s: %s\n", s.ID, s.RootCause)
	}
	return b.String()
}

// findingsJSON is the list as the next message quotes it, one finding a line, in the
// fullest width that fits. When none does, the worst findings are shown and the others
// are named by their ids: nothing is left out in silence.
func findingsJSON(all []finding) string {
	if len(all) == 0 {
		return "(none)"
	}
	for w := range widths {
		var b strings.Builder
		for i := range all {
			b.WriteString(all[i].at(w))
		}
		if b.Len() <= maxListText {
			return withNote(&b, all, w)
		}
	}
	worst := slices.Clone(all)
	slices.SortStableFunc(worst, func(a, b finding) int { return rank(b.Severity) - rank(a.Severity) }) //nolint:gocritic // the signature of slices
	var b strings.Builder
	var left []string
	for i := range worst {
		line := worst[i].at(len(widths) - 1)
		if b.Len()+len(line) > maxListText {
			left = append(left, worst[i].ID)
			continue
		}
		b.WriteString(line)
	}
	return withNote(&b, all, len(widths)-1) + "\nNo room for these findings of your earlier answers, which belong to the list too: " + strings.Join(left, ", ")
}

func withNote(b *strings.Builder, all []finding, w int) string {
	out := strings.TrimSpace(b.String())
	most := widths[w].cells
	if most >= 0 && slices.ContainsFunc(all, func(f finding) bool { return len(f.Cells) > most }) { //nolint:gocritic // the signature of slices
		out += "\n\"more_cells\" counts the cells of a finding that have no room here. They stand in your earlier answers and belong to it too."
	}
	return out
}

// same: both say the same, also when one of them was copied from a message that had
// room for its beginning only.
func same(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	for _, w := range widths {
		if strings.EqualFold(clip(a, w.field), b) || strings.EqualFold(a, clip(b, w.field)) {
			return true
		}
	}
	return false
}
