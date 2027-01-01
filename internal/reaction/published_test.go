package reaction

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

func (d *desk) Published(_ context.Context, _, runID bson.ObjectID) error {
	d.r.SaidRun = runID
	return nil
}

// saidAlready is the task where an earlier try stored the comment of the verdict.
type saidAlready struct{ deskTasks }

func (saidAlready) Review(context.Context, bson.ObjectID, *taskmodel.Review) error {
	return task.ErrCommentExists
}

func TestEffects_APublishedVerdictIsMarkedOnRetry(t *testing.T) {
	d := newDesk(tasktier.HoldsBoth)
	d.r.Attempts = []Attempt{{RunID: bson.NewObjectID()}}
	d.settle(taskmodel.ReviewBack)
	e := &Effects{Records: d, Tasks: saidAlready{deskTasks{d}}, Said: d, Deliveries: d, Merge: d, Owner: d}

	require.NoError(t, e.Finish(t.Context(), d.r.ID))

	assert.Equal(t, d.r.Last().RunID, d.r.SaidRun)
}
