// Package gtd computes the GTD views (perspectives) over a user's tasks:
// Available (next actions), Today, Flagged, Overdue, Due soon, by tag,
// Completed, plus the project review queue.
//
// The engine is a pure function of (tasks, projects, filter, now) so every
// rule below is unit-tested without a database. The service loads the
// user's working set (open tasks + recently completed) once per request.
package gtd

import (
	"sort"
	"time"

	projectmodel "iamhero.dev/internal/project/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Index gives the rules O(1) access to tasks and projects.
type Index struct {
	byID     map[string]*taskmodel.Task
	children map[string][]*taskmodel.Task
	projects map[string]*projectmodel.Project
	// onHold holds the on-hold tag keys (see tagstate.go); nil means none.
	onHold map[string]bool
	// viewer is the signed-in person the views are for ("" for a token or a
	// worker): tasks assigned to someone else are not their next actions.
	viewer string
	now    time.Time
}

// NewIndex builds the lookup tables for one evaluation.
func NewIndex(tasks []*taskmodel.Task, projects []*projectmodel.Project, now time.Time) *Index {
	idx := &Index{
		byID:     make(map[string]*taskmodel.Task, len(tasks)),
		children: map[string][]*taskmodel.Task{},
		projects: make(map[string]*projectmodel.Project, len(projects)),
		now:      now,
	}
	for _, t := range tasks {
		idx.byID[t.ID.Hex()] = t
		if t.ParentTaskID != nil {
			idx.children[t.ParentTaskID.Hex()] = append(idx.children[t.ParentTaskID.Hex()], t)
		}
	}
	for _, p := range projects {
		idx.projects[p.ID.Hex()] = p
	}
	return idx
}

// isOpen reports whether a task is not done. Tasks missing from the working
// set are treated as done (it only drops completed or deleted tasks).
func (idx *Index) isOpen(id string) bool {
	t, ok := idx.byID[id]
	return ok && t.Status != taskmodel.StatusDone
}

// active reports whether a task is real current work: not done and not
// parked on the someday list (HERO-147). Views and counts use this; a
// dependency on a someday task still blocks (isOpen), since the idea has
// not been done.
func active(t *taskmodel.Task) bool {
	return t.Status != taskmodel.StatusDone && !taskmodel.IsParked(t.Status)
}

// projectActive reports whether the task's project lets its tasks be worked on.
func (idx *Index) projectActive(t *taskmodel.Task) bool {
	p, ok := idx.projects[t.ProjectID.Hex()]
	return ok && p.EffectiveStatus() == projectmodel.StatusActive
}

// Available reports whether t is a next action right now:
//   - open, not deferred into the future, in an active project;
//   - every DependsOn and sibling BlockedBy task is done;
//   - it is not on hold (see held.go);
//   - it has no open subtasks (then the subtasks are the actions);
//   - no ancestor (action group) is deferred or waiting on its own deps;
//   - in a sequential project, it is the first open task in order;
//   - none of its tags (or their parent tags) is on hold;
//   - it is not assigned to another member (see assignedToOther).
func (idx *Index) Available(t *taskmodel.Task) bool {
	return idx.Startable(t) && !idx.onHoldNow(t)
}

// Startable is Available without the hold: somebody who starts a run of the
// task, or claims it, may know a way around what it waits for. An open task it
// depends on still stops a run, until the hold is lifted.
func (idx *Index) Startable(t *taskmodel.Task) bool {
	if !active(t) || !idx.projectActive(t) || idx.hasHeldTag(t) || idx.assignedToOther(t) {
		return false
	}
	return !idx.waiting(t) && idx.actionable(t)
}

// actionable is the part of Available that is not about what t itself waits for.
func (idx *Index) actionable(t *taskmodel.Task) bool {
	for _, c := range idx.children[t.ID.Hex()] {
		if active(c) { // a someday subtask is an idea, not an action that blocks
			return false
		}
	}
	// An action group that is deferred or waiting blocks everything inside
	// it, at any depth. A missing ancestor means it was completed/deleted
	// outside the working set, so the branch is not actionable.
	for p := t; p.ParentTaskID != nil; {
		parent, ok := idx.byID[p.ParentTaskID.Hex()]
		if !ok || idx.waiting(parent) {
			return false
		}
		p = parent
	}
	return idx.firstInSequence(t)
}

// waiting reports whether t itself is held back: deferred into the future,
// or a DependsOn / sibling BlockedBy task is still open.
func (idx *Index) waiting(t *taskmodel.Task) bool {
	if t.DeferUntil != nil && t.DeferUntil.After(idx.now) {
		return true
	}
	for _, d := range t.DependsOn {
		if idx.isOpen(d.Hex()) && !t.Passed(&taskmodel.HeldReason{Kind: taskmodel.HeldTask, TaskID: d}) {
			return true
		}
	}
	return idx.blockedBySibling(t)
}

// blockedBySibling: a subtask that must come first is still open.
func (idx *Index) blockedBySibling(t *taskmodel.Task) bool {
	for _, b := range t.BlockedBy {
		if idx.isOpen(b.Hex()) {
			return true
		}
	}
	return false
}

// firstInSequence enforces sequential projects: among the project's open
// root tasks, only the lowest-numbered one (and its subtasks) is available.
func (idx *Index) firstInSequence(t *taskmodel.Task) bool {
	p := idx.projects[t.ProjectID.Hex()]
	if p == nil || p.EffectiveType() != projectmodel.TypeSequential {
		return true
	}
	// Order by the top-level ancestor: a whole action-group tree is "one
	// step" of the sequence. The walk is bounded by the nesting limit.
	root := t
	for i := 0; root.ParentTaskID != nil && i < 8; i++ {
		parent, ok := idx.byID[root.ParentTaskID.Hex()]
		if !ok {
			break
		}
		root = parent
	}
	for _, other := range idx.byID {
		if other.ProjectID == root.ProjectID && other.ParentTaskID == nil &&
			active(other) && other.Number < root.Number {
			return false
		}
	}
	return true
}

// IsOverdue reports whether a due date has passed. A date without a time
// (stored as midnight UTC by the "YYYY-MM-DD" input) is due during that
// whole day, so it only becomes overdue when the day is over.
func IsOverdue(due *time.Time, now time.Time) bool {
	if due == nil {
		return false
	}
	u := due.UTC()
	if u.Hour() == 0 && u.Minute() == 0 && u.Second() == 0 {
		return endOfDay(u).Before(now)
	}
	return u.Before(now)
}

// endOfDay returns the last instant of now's UTC day.
func endOfDay(now time.Time) time.Time {
	y, m, d := now.UTC().Date()
	return time.Date(y, m, d, 23, 59, 59, 0, time.UTC)
}

// sortTasks orders a view: flagged first, then by due date (no due last),
// then priority, then newest key number.
func sortTasks(ts []*taskmodel.Task) {
	rank := map[string]int{"critical": 0, "high": 1, "medium": 2, "low": 3}
	sort.SliceStable(ts, func(i, j int) bool {
		a, b := ts[i], ts[j]
		if a.Flagged != b.Flagged {
			return a.Flagged
		}
		switch {
		case a.DueAt != nil && b.DueAt == nil:
			return true
		case a.DueAt == nil && b.DueAt != nil:
			return false
		case a.DueAt != nil && b.DueAt != nil && !a.DueAt.Equal(*b.DueAt):
			return a.DueAt.Before(*b.DueAt)
		}
		if rank[a.Priority] != rank[b.Priority] {
			return rank[a.Priority] < rank[b.Priority]
		}
		return a.Number > b.Number
	})
}
