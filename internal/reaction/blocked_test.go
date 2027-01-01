package reaction

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// blockedWorld is a task with a review in progress on shaA, started by a hosted session.
type blockedWorld struct {
	halt    *halt
	task    *taskmodel.Task
	stopped []string // what was stopped or ended, in order
}

type blockedRuns struct{ w *blockedWorld }

func (r blockedRuns) Stop(context.Context, bson.ObjectID, bson.ObjectID, string) error {
	r.w.stopped = append(r.w.stopped, "run")
	return nil
}

func (w *blockedWorld) blocked(t *testing.T) *Blocked {
	t.Helper()
	stop := func(context.Context, bson.ObjectID) error {
		w.stopped = append(w.stopped, "records")
		return nil
	}
	tasks, holds := taskmocks.NewStorage(t), taskmocks.NewHandoffs(t)
	tasks.EXPECT().FindByID(mock.Anything, w.task.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		c := *w.task
		return &c, nil
	}).Maybe()
	holds.EXPECT().EndReview(mock.Anything, w.task.ID.Hex(), mock.Anything).Run(func(context.Context, string, string) {
		w.stopped, w.task.ReviewHold = append(w.stopped, "hold"), nil
	}).Return(nil).Maybe()
	return &Blocked{Records: w.halt, Stop: stop, Tasks: tasks, Holds: holds, Hosted: blockedRuns{w}}
}

func newBlockedWorld(held string) *blockedWorld {
	session := "codex-run-" + bson.NewObjectID().Hex()
	return &blockedWorld{
		halt: &halt{world: &world{}},
		task: &taskmodel.Task{ID: bson.NewObjectID(), ReviewHold: &taskmodel.ReviewHold{ID: bson.NewObjectID(), SHA: held, SessionID: session}},
	}
}

func TestBlockedHead_LateVerdictIsRecordOnly(t *testing.T) {
	w := newBlockedWorld(shaA)
	r := running(w.task.ID, tasktier.ReviewCodex, shaA)
	r.Attempts[0].Session = "codex-a"
	w.halt.stored = []*Record{r}
	ctx := tenant.Set(t.Context(), "alice")

	require.NoError(t, w.blocked(t).EndReviews(ctx, w.task.ID, r.Repo, shaA))

	q := RequestOf([]Record{*r}, r.Attempts[0].RunID.Hex())
	require.NotNil(t, q)
	assert.False(t, q.Open)
	assert.NotEmpty(t, q.RecordOnly())
	assert.Equal(t, []string{"records", "run", "hold"}, w.stopped, "the run before the hold")
	require.NoError(t, w.blocked(t).EndReviews(ctx, w.task.ID, r.Repo, shaA), "a repeat does nothing new")
}

func TestBlockedHead_KeepsOtherHeads(t *testing.T) {
	w := newBlockedWorld(shaB)
	other, release := running(w.task.ID, tasktier.ReviewCodex, shaB), running(w.task.ID, tasktier.ReviewCodex, shaA)
	release.ForRelease = true
	w.halt.stored = []*Record{other, release}

	require.NoError(t, w.blocked(t).EndReviews(tenant.Set(t.Context(), "alice"), w.task.ID, other.Repo, shaA))

	assert.False(t, other.Stale || release.Stale)
	assert.NotNil(t, w.task.ReviewHold)
	assert.Equal(t, []string{"records"}, w.stopped)
}
