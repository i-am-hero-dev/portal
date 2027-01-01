package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// holdsAndStandings is what the comment service is to the tools. The interfaces
// are renamed, or each embedded field would hide the method of its own name.
type holdsAndStandings struct {
	holdsReader
	standingsReader
}

type holdsReader interface{ task.Holds }

type standingsReader interface{ task.Standings }

// A list of review or hold says how far each task has got, as facts: "none" where
// there is no verdict, and an empty list where nothing is unanswered. No other
// list asks for it.
func TestListTasks_HowFarATaskInReviewHasGot(t *testing.T) {
	r := newRig(t)
	holds, standings := taskmocks.NewHolds(t), taskmocks.NewStandings(t)
	r.cfg.Holds = holdsAndStandings{holds, standings}
	holds.EXPECT().Holds(mock.Anything, mock.Anything).Return(nil, nil)
	done, fresh := r.newTask("WORK-2", "reviewed"), r.newTask("WORK-3", "fresh")
	now, live := utc.Now(), true
	got := map[bson.ObjectID]*task.Standing{
		done.ID: {
			Verdict: taskmodel.ReviewOK, VerdictAt: timeAt("2026-12-01T10:00:00Z"), SHA: "cccccccc", Live: &live, OpenQuestions: 1,
			Unanswered: []string{"S3"}, ChangedAt: now.Add(-57 * time.Minute),
		},
		fresh.ID: {ChangedAt: now.Add(-90 * time.Minute)},
	}
	for _, status := range []string{taskmodel.StatusReview, taskmodel.StatusHold} {
		done.Status, fresh.Status = status, status
		standings.EXPECT().Standings(mock.Anything, mock.Anything).Return(got, nil).Once()
	}
	r.tasks.Service.EXPECT().List(mock.Anything, r.project.ID.Hex()).Return(tasksOf(done, fresh), nil)
	r.serve()

	for _, status := range []string{taskmodel.StatusReview, taskmodel.StatusHold} {
		done.Status, fresh.Status = status, status
		out := r.listed(map[string]any{"project_key": "WORK", "status": status})
		require.Len(t, out.Tasks, 2)
		one, two := out.Tasks[0].Standing, out.Tasks[1].Standing
		require.NotNil(t, one)
		require.NotNil(t, two)
		assert.Equal(t, []any{"ok", "2026-12-01T10:00:00Z", "cccccccc", 1}, []any{one.Verdict, one.VerdictAt, one.SHA, one.OpenQuestions})
		assert.Equal(t, &live, one.Deployed)
		assert.Equal(t, []string{"S3"}, one.Unanswered)
		assert.InDelta(t, 0.95, one.HoursSinceChange, 0.1)
		assert.Equal(t, "none", two.Verdict)
		assert.Empty(t, two.VerdictAt)
		assert.Nil(t, two.Deployed)
		assert.Equal(t, []string{}, two.Unanswered)
		assert.InDelta(t, 1.5, two.HoursSinceChange, 0.05)
	}
	open := r.listed(map[string]any{"open_only": true})
	require.NotEmpty(t, open.Tasks)
	assert.Nil(t, open.Tasks[0].Standing, "only in a list of one of the two")
}
