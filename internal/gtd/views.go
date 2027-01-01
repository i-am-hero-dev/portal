// Package gtd — views.go defines the built-in perspectives and the filter.
package gtd

import (
	"time"

	"iamhero.dev/internal/search"

	taskmodel "iamhero.dev/internal/task/model"
)

// View kinds.
const (
	ViewAvailable = "available" // next actions
	ViewToday     = "today"     // due today or overdue, plus flagged available
	ViewFlagged   = "flagged"
	ViewOverdue   = "overdue"
	ViewDueSoon   = "due_soon" // due within Filter.DueWithinDays (default 7)
	ViewCompleted = "completed"
	ViewAll       = "all"      // every open task
	ViewSomeday   = "someday"  // parked ideas, for the weekly review (HERO-147)
	ViewToCheck   = "to_check" // tasks in status review: handed over, waiting for a check
	ViewHold      = "hold"     // tasks that wait for something
)

// IsValidView reports whether v is a known view kind.
func IsValidView(v string) bool {
	switch v {
	case ViewAvailable, ViewToday, ViewFlagged, ViewOverdue, ViewDueSoon, ViewCompleted, ViewAll, ViewSomeday, ViewToCheck, ViewHold:
		return true
	}
	return false
}

// Filter selects tasks. View is required; the rest narrow it down.
type Filter struct {
	View          string `bson:"view"                    json:"view"`
	Tag           string `bson:"tag,omitempty"           json:"tag,omitempty"`
	ProjectID     string `bson:"projectID,omitempty"     json:"projectID,omitempty"`
	DueWithinDays int    `bson:"dueWithinDays,omitempty" json:"dueWithinDays,omitempty"`
	Search        string `bson:"search,omitempty"        json:"search,omitempty"`
	// Status keeps the tasks with this status, as the lists show it ("hold").
	Status string `bson:"status,omitempty" json:"status,omitempty"`
	// Unclaimed hides tasks an agent currently holds (what agents pick from).
	Unclaimed bool `bson:"unclaimed,omitempty" json:"unclaimed,omitempty"`
	// Mine keeps only the tasks assigned to the viewer. With no viewer (a
	// token) it selects nothing, rather than silently showing everyone's.
	Mine bool `bson:"mine,omitempty" json:"mine,omitempty"`
	// Tier narrows to tasks whose effective tier is this name, or "unknown".
	// The index knows nothing of tiers: the web list handler applies it
	// through the tier service after the view is built.
	Tier string `bson:"tier,omitempty" json:"tier,omitempty"`
	// TierExplicit is set by a perspective page whose saved filter has a tier:
	// every link of the page then carries tier= (empty after "any"), so the
	// saved tier is applied only when the URL says nothing about it. Not stored.
	TierExplicit bool `bson:"-" json:"-"`
	// StatusExplicit is the same for a saved filter with a status.
	StatusExplicit bool `bson:"-" json:"-"`
	// TierSaved is set by a perspective page while Tier is the saved one. Such
	// a page opens also when no project has that tier any more. Not stored.
	TierSaved bool `bson:"-" json:"-"`
}

// Apply returns the tasks of the working set that the filter selects, sorted.
func (idx *Index) Apply(f Filter) []*taskmodel.Task {
	out := make([]*taskmodel.Task, 0)
	for _, t := range idx.byID {
		if idx.inView(t, f) && idx.matchesNarrowing(t, f) {
			out = append(out, t)
		}
	}
	sortTasks(out)
	return out
}

func (idx *Index) inView(t *taskmodel.Task, f Filter) bool {
	open := active(t) // someday ideas stay out of every working view
	eod := endOfDay(idx.now)
	switch f.View {
	case ViewAvailable:
		return idx.Available(t)
	case ViewToday:
		dueToday := open && t.DueAt != nil && !t.DueAt.After(eod)
		return dueToday || (t.Flagged && idx.Available(t))
	case ViewFlagged:
		return open && t.Flagged && idx.projectActive(t)
	case ViewOverdue:
		return open && IsOverdue(t.DueAt, idx.now)
	case ViewDueSoon:
		days := f.DueWithinDays
		if days <= 0 {
			days = 7
		}
		return open && t.DueAt != nil && !t.DueAt.After(eod.AddDate(0, 0, days))
	case ViewCompleted:
		return t.Status == taskmodel.StatusDone
	case ViewSomeday:
		return taskmodel.IsParked(t.Status)
	case ViewToCheck:
		return t.Status == taskmodel.StatusReview
	case ViewHold:
		return idx.onHoldNow(t)
	case ViewAll:
		return open
	}
	return false
}

func (idx *Index) matchesNarrowing(t *taskmodel.Task, f Filter) bool {
	if f.Status != "" && t.Status != f.Status {
		return false
	}
	if f.Unclaimed && t.Claim.ActiveAt(idx.now) {
		return false
	}
	if f.Mine && (idx.viewer == "" || t.AssigneeID == nil || *t.AssigneeID != idx.viewer) {
		return false
	}
	if f.ProjectID != "" && t.ProjectID.Hex() != f.ProjectID {
		return false
	}
	if f.Tag != "" {
		want, err := taskmodel.ParseTagRef(f.Tag) // "person" or "person:anna"
		if err != nil || !taskmodel.HasTag(t.Tags, want) {
			return false
		}
	}
	// Word forms match ("пошуку" finds "пошук"), every word must be there.
	if f.Search != "" && !search.Matches(f.Search, t) {
		return false
	}
	return true
}

// Counts returns how many tasks each built-in view holds (sidebar badges).
func (idx *Index) Counts() map[string]int {
	counts := map[string]int{}
	for _, v := range []string{ViewAvailable, ViewToday, ViewFlagged, ViewOverdue, ViewToCheck, ViewHold} {
		counts[v] = len(idx.Apply(Filter{View: v}))
	}
	return counts
}

// TagCounts returns the number of available tasks per tag key, so the
// contexts list shows where work can be done right now. Counts roll up:
// a task tagged "errands/hardware" also counts for "errands", once even
// when it carries several tags under the same parent.
func (idx *Index) TagCounts() map[string]int {
	counts := map[string]int{}
	for k := range idx.onHold {
		counts[k] += 0 // an on-hold tag stays listed so it can be resumed
	}
	for _, t := range idx.byID {
		if !active(t) {
			continue
		}
		available := idx.Available(t)
		seen := map[string]bool{}
		for _, tg := range t.Tags {
			for _, k := range taskmodel.TagLineage(tg.Key) {
				if seen[k] {
					continue
				}
				seen[k] = true
				if available {
					counts[k]++
				} else {
					counts[k] += 0
				}
			}
		}
	}
	return counts
}

// CompletedWindow is how far back the working set has closed tasks: the Completed view
// shows them, and an open subtask needs its parent.
const CompletedWindow = 7 * 24 * time.Hour
