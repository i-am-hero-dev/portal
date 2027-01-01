package tasks_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/tasks"
	"iamhero.dev/internal/secscan/tasks/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func held() model.Finding {
	return model.Finding{ID: bson.NewObjectID(), TenantID: "alice", ProjectID: bson.NewObjectID(), SHA: "abcdef0123", Hold: model.Held, TaskKey: "DEMO-1"}
}

// No comment is asked of Notes: the mock fails the test on any call.
func TestTell_NoTaskToTellItOn(t *testing.T) {
	gone := utc.Now()
	for name, tc := range map[string]struct {
		key     string
		project error
		found   *taskmodel.Task
		findErr error
	}{
		"never had one":   {},
		"deleted":         {key: "DEMO-1", found: &taskmodel.Task{DeletedAt: &gone}},
		"not there":       {key: "DEMO-1", findErr: task.ErrTaskNotFound},
		"project is gone": {key: "DEMO-1", project: project.ErrProjectNotFound},
		"project deleted": {key: "DEMO-1", project: errx.NotFound("the project was deleted")},
	} {
		t.Run(name, func(t *testing.T) {
			fd := held()
			fd.TaskKey = tc.key
			store, finder := mocks.NewTellStore(t), mocks.NewFinder(t)
			store.EXPECT().ToTell(mock.Anything, tasks.Batch).Return([]model.Finding{fd}, nil)
			store.EXPECT().Told(mock.Anything, fd.ID).Return(nil).Once()
			if tc.found != nil || tc.findErr != nil {
				finder.EXPECT().FindBySecFinding(mock.Anything, fd.ProjectID, fd.ID).Return(tc.found, tc.findErr)
			}
			teller := &tasks.Teller{Store: store, Tasks: finder, Notes: mocks.NewNotes(t), Said: mocks.NewSaid(t), Log: zap.NewNop(),
				Alive: func(context.Context, bson.ObjectID) error { return tc.project }}

			failed, err := teller.TellWaiting(context.Background())

			require.NoError(t, err)
			assert.Zero(t, failed)
		})
	}
}

// The time of the pass ends inside a finding: it goes behind the others, the rest is not tried.
func TestTell_TheTimeOfThePassEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	first, second := held(), held()
	store, finder := mocks.NewTellStore(t), mocks.NewFinder(t)
	store.EXPECT().ToTell(mock.Anything, tasks.Batch).Return([]model.Finding{first, second}, nil)
	finder.EXPECT().FindBySecFinding(mock.Anything, first.ProjectID, first.ID).RunAndReturn(
		func(context.Context, bson.ObjectID, bson.ObjectID) (*taskmodel.Task, error) {
			cancel()
			return nil, context.Canceled
		})
	store.EXPECT().TellTried(mock.Anything, first.ID, mock.Anything).RunAndReturn(
		func(ctx context.Context, _ bson.ObjectID, _ time.Time) error {
			assert.NoError(t, ctx.Err(), "the mark is written although the pass is over")
			return nil
		}).Once()
	teller := &tasks.Teller{Store: store, Tasks: finder, Notes: mocks.NewNotes(t), Said: mocks.NewSaid(t), Log: zap.NewNop(),
		Alive: func(context.Context, bson.ObjectID) error { return nil }}

	failed, err := teller.TellWaiting(ctx)

	require.ErrorIs(t, err, context.Canceled)
	assert.Equal(t, 1, failed)
}
