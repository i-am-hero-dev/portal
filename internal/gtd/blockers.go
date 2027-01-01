// Package gtd — blockers.go names what holds a task back, so a list can say
// "⛓ HERO-30" instead of a task silently missing from Next actions.
package gtd

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// Blockers returns the keys of the still-open tasks t waits on: its
// DependsOn tasks, then the siblings in BlockedBy, without duplicates. A
// blocker outside the working set was finished more than a week ago or
// deleted, so it no longer blocks (isOpen is false) and is not listed.
func (idx *Index) Blockers(t *taskmodel.Task) []string {
	var keys []string
	seen := map[string]bool{}
	add := func(ids []bson.ObjectID) {
		for _, id := range ids {
			h := id.Hex()
			if seen[h] || !idx.isOpen(h) {
				continue
			}
			seen[h] = true
			keys = append(keys, idx.byID[h].Key)
		}
	}
	for _, id := range t.DependsOn { // one that somebody works around holds nothing back
		if !t.Passed(&taskmodel.HeldReason{Kind: taskmodel.HeldTask, TaskID: id}) {
			add([]bson.ObjectID{id})
		}
	}
	add(t.BlockedBy)
	return keys
}

// KeyOf returns the key of a task in the working set ("" when absent).
func (idx *Index) KeyOf(id string) string {
	if t, ok := idx.byID[id]; ok {
		return t.Key
	}
	return ""
}

// BlockedCount counts the open tasks that match f's narrowing (tag, project,
// search, unclaimed) and wait on an open task or are on hold. Next actions leaves
// them out, so its header says how many there are and links to the full list.
func (idx *Index) BlockedCount(f Filter) int {
	f.View = ViewAll
	n := 0
	for _, t := range idx.Apply(f) {
		if len(idx.Blockers(t)) > 0 || idx.onHoldNow(t) {
			n++
		}
	}
	return n
}
