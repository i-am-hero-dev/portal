package release

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// The way back of a merge is no new hand-over, also past a todo that says nobody held the task.
func TestMovedToReview_TheMergeBroughtAnUnheldTaskBack(t *testing.T) {
	first := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	move := func(from, to, by, reason string, minute int) taskmodel.StatusChange {
		return taskmodel.StatusChange{From: from, To: to, ChangedBy: by, Reason: reason, ChangedAt: first.Add(time.Duration(minute) * time.Minute)}
	}
	merge := deliverymodel.AutoMergeActor
	facts := &CloseFacts{Task: &taskmodel.Task{StatusHistory: []taskmodel.StatusChange{
		move(taskmodel.StatusInProgress, taskmodel.StatusReview, "alice", "", 0),
		move(taskmodel.StatusReview, taskmodel.StatusInProgress, merge, "", 1),
		move(taskmodel.StatusInProgress, taskmodel.StatusTodo, "system", taskmodel.NobodyHoldsIt, 2),
		move(taskmodel.StatusTodo, taskmodel.StatusReview, merge, "", 4),
	}}}

	assert.Equal(t, first, facts.movedToReview())

	facts.Task.StatusHistory[2].Reason = "" // somebody put it to todo
	assert.Equal(t, first.Add(4*time.Minute), facts.movedToReview())
}
