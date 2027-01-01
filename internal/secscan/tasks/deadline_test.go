package tasks

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/tasks/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

// The finding that used up the time goes to the back; the one behind it was not tried.
func TestFileWaiting_TheTimeOfTheSweepEnds(t *testing.T) {
	t.Parallel()
	ctx, end := context.WithCancel(t.Context())
	slow, behind := model.Finding{ID: bson.NewObjectID()}, model.Finding{ID: bson.NewObjectID()}
	store, all := mocks.NewStore(t), mocks.NewTasks(t)
	store.EXPECT().Waiting(mock.Anything, Batch).Return([]model.Finding{slow, behind}, nil).Once()
	all.EXPECT().FindBySecFinding(mock.Anything, mock.Anything, slow.ID).RunAndReturn(
		func(ctx context.Context, _, _ bson.ObjectID) (*taskmodel.Task, error) {
			end()
			return nil, ctx.Err()
		}).Once()
	store.EXPECT().Tried(mock.MatchedBy(func(c context.Context) bool { return c.Err() == nil }), slow.ID, mock.Anything).Return(nil).Once()

	filed, failed, err := (&Filer{Store: store, Tasks: all, Log: zap.NewNop()}).FileWaiting(ctx)
	require.ErrorIs(t, err, context.Canceled)
	require.Equal(t, []int{0, 1}, []int{filed, failed})
}
