package gtd

import taskmodel "iamhero.dev/internal/task/model"

// onHoldNow reports whether t itself is on hold.
func (idx *Index) onHoldNow(t *taskmodel.Task) bool { return t.Status == taskmodel.StatusHold }

// HeldBack returns the tasks that f selects and that would be next actions if
// they were not on hold, sorted.
func (idx *Index) HeldBack(f Filter) []*taskmodel.Task {
	out := make([]*taskmodel.Task, 0)
	for _, t := range idx.byID {
		if idx.matchesNarrowing(t, f) && idx.onlyHeld(t) {
			out = append(out, t)
		}
	}
	sortTasks(out)
	return out
}

// onlyHeld: t is on hold, and nothing else keeps it from being a next action.
func (idx *Index) onlyHeld(t *taskmodel.Task) bool {
	if !active(t) || !idx.projectActive(t) || idx.hasHeldTag(t) || idx.assignedToOther(t) {
		return false
	}
	deferred := t.DeferUntil != nil && t.DeferUntil.After(idx.now)
	return !deferred && !idx.blockedBySibling(t) && idx.onHoldNow(t) && idx.actionable(t)
}
