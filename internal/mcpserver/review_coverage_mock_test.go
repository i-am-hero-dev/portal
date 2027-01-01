package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// A covered finding is linked, not filed, and brings the collecting task no scenario.
func TestReviewTask_ACoveredFindingIsLinked(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	stored := v.stores()
	v.answered(id, rvSHA)
	later := v.newTask("WORK-7", "findings")
	v.has(later)
	cover := *v.work
	cover.ID, cover.Key, cover.Status = bson.NewObjectID(), "WORK-9", taskmodel.StatusTodo
	v.cfg.Coverage = func(context.Context, []string) ([]*taskmodel.Task, error) { return []*taskmodel.Task{&cover}, nil }
	files := mocks.NewFollowUps(t)
	files.EXPECT().File(mock.Anything, mock.Anything, rvSHA, mock.MatchedBy(func(ps []taskmodel.ReviewPoint) bool {
		return len(ps) == 1 && ps[0].What == "new work, see WORK-9"
	})).Return("WORK-7", nil).Once()
	v.cfg.FollowUps = files
	v.adds(later, 0, rvScenario("new work"))
	v.serve()

	args := v.verdict(id, "ok")
	args["follow_ups"] = []map[string]any{
		rvTested("should", "tracked already", map[string]any{"covered_by": "WORK-9", "scenario": rvScenario("tracked")}),
		rvTested("should", "new work, see WORK-9", map[string]any{"scenario": rvScenario("new work")}),
	}
	out := v.must("review_task", args)
	assert.Contains(t, out, `{"finding":1,"task_key":"WORK-9","kind":"covered"}`)
	assert.Contains(t, out, `{"finding":2,"task_key":"WORK-7","kind":"filed"}`)
	require.NotNil(t, stored.review)
	assert.Equal(t, "WORK-7", stored.review.FollowUpTask)
}
