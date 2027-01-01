package release

import (
	"time"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// movedToReview is when the task was last handed over: a step of iamhero itself (Auto) is no
// hand-over, nor is the auto-merge that took it out for a failed check and put it back.
func (f *CloseFacts) movedToReview() time.Time {
	var at time.Time
	for i := range f.Task.StatusHistory {
		if c := &f.Task.StatusHistory[i]; c.To == taskmodel.StatusReview && !c.Auto && c.ChangedAt.After(at) && !f.putBackByMerge(i) {
			at = c.ChangedAt
		}
	}
	return at
}

func (f *CloseFacts) putBackByMerge(i int) bool {
	h := f.Task.StatusHistory
	j := i - 1
	// A task nobody held went to todo meanwhile, and the merge handed it over from there.
	if j > 0 && h[i].From == taskmodel.StatusTodo && h[j].Reason == taskmodel.NobodyHoldsIt {
		j--
	}
	return j >= 0 && h[i].ChangedBy == deliverymodel.AutoMergeActor && h[j].ChangedBy == deliverymodel.AutoMergeActor && h[j].From == taskmodel.StatusReview
}
