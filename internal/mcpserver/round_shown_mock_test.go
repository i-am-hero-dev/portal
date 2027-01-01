package mcpserver_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// What a reviewed task still waits for is read once for all shown tasks and is in the
// list and in the task; the task also shows where the follow-ups of a review went.
func TestListAndGetTask_ShowWhatAReviewedTaskWaitsFor(t *testing.T) {
	r := newRoundRig(t)
	other := r.newTask("WORK-2", "second")
	other.Status = taskmodel.StatusReview
	r.said = []*taskmodel.Comment{{ID: bson.NewObjectID(), Review: &taskmodel.Review{
		Verdict: taskmodel.ReviewOK, SHA: rrSHA, FollowUpTask: "WORK-9",
		FollowUps: []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityNit, What: "a typo"}},
	}}}
	holds := taskmocks.NewHolds(t)
	r.cfg.Holds = holds
	held := map[bson.ObjectID]*task.Held{r.work.ID: {Review: &taskmodel.ReviewWait{Tasks: []string{"WORK-7"}}}}
	holds.EXPECT().Holds(mock.Anything, mock.MatchedBy(func(ts []*taskmodel.Task) bool { return len(ts) == 2 })).Return(held, nil).Once()
	holds.EXPECT().Holds(mock.Anything, mock.MatchedBy(func(ts []*taskmodel.Task) bool { return len(ts) == 1 })).Return(held, nil).Once()
	r.tasks.Service.EXPECT().List(mock.Anything, mock.Anything).Return([]*taskmodel.Task{r.work, other}, nil)
	r.serve()

	list := r.must("list_tasks", map[string]any{"project_key": "WORK", "status": "review"})
	assert.Contains(t, list, `"review_waits":"ok, waits for WORK-7"`)
	assert.Contains(t, list, `"key":"WORK-2"`)

	one := r.must("get_task", map[string]any{"task_key": "WORK-1", "comments": true})
	assert.Contains(t, one, `"review_waits":"ok, waits for WORK-7"`)
	assert.Contains(t, one, `"follow_ups"`)
	assert.Contains(t, one, `WORK-9`)
}

// A task on hold for something out of the token's sight says so and not what it is.
func TestGetTask_AHoldWhoseReasonIsNotSeen(t *testing.T) {
	r := newRoundRig(t)
	holds := taskmocks.NewHolds(t)
	r.cfg.Holds = holds
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(nil, nil)
	r.work.Status, r.work.HeldFrom = taskmodel.StatusHold, taskmodel.StatusReview
	out := r.serve().must("get_task", map[string]any{"task_key": "WORK-1"})
	assert.Contains(t, out, "waits for something this token cannot see")
}
