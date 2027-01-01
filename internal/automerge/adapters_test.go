package automerge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

// racingTasks is a task that somebody else moves right after a read of it.
type racingTasks struct {
	taskdomain.Service
	t     taskmodel.Task
	moves []string
	last  *taskdomain.UpdateInput
}

func (r *racingTasks) GetByID(context.Context, string) (*taskmodel.Task, error) {
	seen := r.t
	for _, to := range r.moves {
		r.move(to)
	}
	r.moves = nil
	return &seen, nil
}

func (r *racingTasks) move(to string) {
	r.t.StatusHistory = append(r.t.StatusHistory, taskmodel.StatusChange{From: r.t.Status, To: to})
	r.t.Status = to
	r.t.Rev++
}

func (r *racingTasks) Update(_ context.Context, _ string, in *taskdomain.UpdateInput) (*taskmodel.Task, error) {
	if in.From != nil && in.From.Rev != r.t.Rev {
		return nil, taskdomain.ErrTaskChanged
	}
	r.t.Status, r.last = *in.Status, in
	return &r.t, nil
}

// A move holds only while nobody moved the task since the caller read it.
func TestServiceTasks_MoveStatus(t *testing.T) {
	const review, work, cancelled = taskmodel.StatusReview, taskmodel.StatusInProgress, taskmodel.StatusCancelled
	for name, tc := range map[string]struct {
		before, during []string // moves of somebody else
		want           string
		moved          bool
	}{
		"moves":                               {want: work, moved: true},
		"closed before the move":              {before: []string{cancelled}, want: cancelled},
		"closed just while it moves":          {during: []string{cancelled}, want: cancelled},
		"handed over again before the move":   {before: []string{work, review}, want: review},
		"handed over again while it is moved": {during: []string{work, review}, want: review},
	} {
		t.Run(name, func(t *testing.T) {
			tasks := &racingTasks{t: taskmodel.Task{ID: bson.NewObjectID(), Status: review, StatusHistory: []taskmodel.StatusChange{{From: work, To: review}}}}
			seen := tasks.t
			for _, to := range tc.before {
				tasks.move(to)
			}
			tasks.moves = tc.during
			moved, err := ServiceTasks{Tasks: tasks}.MoveStatus(t.Context(), &seen, work)
			require.NoError(t, err)
			assert.Equal(t, tc.moved, moved)
			assert.Equal(t, tc.want, tasks.t.Status)
		})
	}
}

// The move of a back names its commit, a move for another reason does not.
func TestServiceTasks_SendBackNamesTheCommit(t *testing.T) {
	tasks := &racingTasks{t: taskmodel.Task{ID: bson.NewObjectID(), Status: taskmodel.StatusReview}}
	seen := tasks.t
	moved, err := ServiceTasks{Tasks: tasks}.SendBack(t.Context(), &seen, sha1)
	require.NoError(t, err)
	assert.True(t, moved)
	assert.Equal(t, taskmodel.StatusInProgress, tasks.t.Status)
	assert.Equal(t, sha1, tasks.last.SentBackAt)
	seen = tasks.t
	_, err = ServiceTasks{Tasks: tasks}.MoveStatus(t.Context(), &seen, taskmodel.StatusReview)
	require.NoError(t, err)
	assert.Empty(t, tasks.last.SentBackAt)
	assert.Empty(t, tasks.last.MovedFor)
	seen = tasks.t
	_, err = ServiceTasks{Tasks: tasks}.MoveFor(t.Context(), &seen, taskmodel.StatusInProgress, "k", nil)
	require.NoError(t, err)
	assert.Equal(t, "k", tasks.last.MovedFor)
	assert.False(t, tasks.last.ConflictBack)
	tasks.t.Status, seen.Status = taskmodel.StatusReview, taskmodel.StatusReview
	_, err = ServiceTasks{Tasks: tasks}.MoveForConflict(t.Context(), &seen, "c", nil)
	require.NoError(t, err)
	assert.True(t, tasks.last.ConflictBack)
}

// The owner closes the task in the moment its check fails: it stays closed, and
// the comment does not say that it is in progress.
func TestActivity_ATaskClosedMeanwhileIsNotMoved(t *testing.T) {
	w := newWorld(t, taskmodel.StatusReview)
	w.tasks.closing = taskmodel.StatusCancelled
	w.gh.repo.checks = append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "failure"})
	w.run(t)
	assert.Empty(t, w.tasks.moves)
	assert.Equal(t, taskmodel.StatusCancelled, w.tasks.task.Status)
	require.Len(t, w.tasks.comments, 1)
	assert.NotContains(t, w.tasks.comments[0], "back in progress")
}
