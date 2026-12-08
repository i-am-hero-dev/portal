// Package gtd — top_contexts.go picks the few contexts the sidebar shows
// (HERO-317).
package gtd

import (
	"sort"

	taskmodel "iamhero.dev/internal/task/model"
)

// SidebarContextLimit is how many contexts the sidebar lists; the rest are
// one click away on the contexts page (ALL).
const SidebarContextLimit = 7

// TopContexts returns the busiest plain contexts and how many plain
// contexts open tasks use in all (so the sidebar can say what it left out): tags with no value
// ("computer", "errands/hardware"), counted by available tasks, most first
// (ties by name), only those with at least one, at most n. A key:value tag
// ("repo:iamhero", "person:sasha", "area:…", "goal:…") is metadata about
// the task, not a place or tool to work with, so it never counts here: the
// owner saw area/goal/person/repo crowd out the real contexts. Those stay on
// the contexts page. A nested tag also counts for its parents, as in
// TagCounts, and is listed under its full key since the list is flat.
func (idx *Index) TopContexts(n int) (top []TagCount, total int) {
	counts := map[string]int{}
	used := map[string]bool{} // every plain context of an open task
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
				used[k] = true
				if available && !seen[k] {
					seen[k] = true
					counts[k]++
				}
			}
		}
	}
	out := make([]TagCount, 0, len(counts))
	for k, v := range counts {
		out = append(out, TagCount{Key: k, Available: v})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Available != out[j].Available {
			return out[i].Available > out[j].Available
		}
		return out[i].Key < out[j].Key
	})
	if len(out) > n {
		out = out[:n]
	}
	return out, len(used)
}
