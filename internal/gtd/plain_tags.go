// Package gtd — plain_tags.go builds the rows of the contexts page
// (HERO-318): the plain contexts only, with available and open counts.
package gtd

import (
	"sort"
	"strings"

	taskmodel "iamhero.dev/internal/task/model"
)

// ContextRow is one plain context on the contexts page.
type ContextRow struct {
	TagCount
	// Open counts every open task with the context (Available is the part
	// that can be done now), so a "0 now" row explains itself.
	Open int `json:"open"`
}

// PlainContexts returns the plain contexts (tags with no value) of open
// tasks, nested under their parents, with available and open counts. A
// paused context stays listed even with no tasks, so it can be resumed.
// key:value tags are not here: they are metadata, listed by TagValues.
func (idx *Index) PlainContexts() []ContextRow {
	open := map[string]int{}
	avail := map[string]int{}
	for k := range idx.onHold {
		open[k] += 0
	}
	for _, t := range idx.byID {
		if !active(t) {
			continue
		}
		available := idx.Available(t)
		seen := map[string]bool{}
		for _, tg := range t.Tags {
			if tg.Value != "" {
				continue
			}
			for _, k := range taskmodel.TagLineage(tg.Key) {
				if seen[k] {
					continue
				}
				seen[k] = true
				open[k]++
				if available {
					avail[k]++
				}
			}
		}
	}
	out := make([]ContextRow, 0, len(open))
	for k, n := range open {
		out = append(out, ContextRow{
			TagCount: TagCount{
				Key: k, Available: avail[k],
				Depth:      strings.Count(k, taskmodel.TagSeparator),
				OnHold:     idx.onHold[k],
				ParentHeld: !idx.onHold[k] && idx.tagOnHold(k),
			},
			Open: n,
		})
	}
	sortKey := func(k string) string { return strings.ReplaceAll(k, taskmodel.TagSeparator, "\x00") }
	sort.Slice(out, func(i, j int) bool { return sortKey(out[i].Key) < sortKey(out[j].Key) })
	return out
}
