package mergeclose

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
)

type endedBy struct {
	pulls []string
	after func()
	err   error
}

func (e *endedBy) EndMergeQuestions(_ context.Context, _ bson.ObjectID, merged []task.MergedPull) error {
	for i := range merged {
		e.pulls = append(e.pulls, merged[i].String()+" as "+merged[i].SHA)
	}
	if e.after != nil {
		e.after()
	}
	return e.err
}

func (w *world) runWith(q Questions) (string, error) {
	a := &Activity{Records: w, Tasks: w, Rule: w, Said: w, Questions: q}
	return a.Run(context.Background(), Input{TenantID: "acme", TaskID: w.task.ID.Hex()})
}

// A question can wait for one merge while another pull request is open, and the task is on
// hold for it then.
func TestActivity_AnswersOnlyTheMergedOne(t *testing.T) {
	w, q := newWorld(), &endedBy{}
	w.task.Status = taskmodel.StatusHold
	w.rec.PRs = append(w.rec.PRs, model.PR{Repo: "acme/web", Number: 13, State: model.PROpen}, model.PR{Repo: "acme/app", Number: 14, State: model.PRMerged, Fork: true})
	_, err := w.runWith(q)
	require.NoError(t, err)
	assert.Equal(t, []string{"#12 of acme/app as " + squash}, q.pulls)
	assert.Empty(t, w.moves)
}

func TestActivity_ClosesAfterTheQuestion(t *testing.T) {
	w := newWorld()
	w.refuses = errors.New("a question is open")
	why, err := w.runWith(&endedBy{after: func() { w.refuses = nil }})
	require.NoError(t, err)
	assert.Empty(t, why)
	assert.Equal(t, []string{taskmodel.StatusDone}, w.moves, "in the same look")

	w = newWorld()
	_, err = w.runWith(&endedBy{err: errors.New("db down")})
	require.Error(t, err, "tried again")
	assert.Empty(t, w.moves)
}

func (w *world) MoveForConflict(ctx context.Context, seen *taskmodel.Task, key string, still func(context.Context) (bool, error)) (bool, error) {
	return w.MoveFor(ctx, seen, taskmodel.StatusInProgress, key, still)
}
