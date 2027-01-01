package service

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	deliverymodel "iamhero.dev/internal/delivery/model"
	runmocks "iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// epicDesk is what the reviews read: the machines, the tasks, what was said on them,
// what a hosted Codex worked on and what was merged.
type epicDesk struct {
	machines []*model.Runner
	subs     []*taskmodel.Task
	comments map[bson.ObjectID][]*taskmodel.Comment
	person   string
	mu       sync.Mutex // the machines may be read by two starts at once
	worked   []bson.ObjectID
	merged   []deliverymodel.Delivery

	runners    *runmocks.Storage
	written    *taskmocks.CommentStorage
	codex      *runmocks.CodexWorked
	tasks      *taskmocks.Storage
	deliveries *deliverymocks.Storage
}

func newEpicDesk(t *testing.T) *epicDesk {
	t.Helper()
	d := &epicDesk{
		runners: runmocks.NewStorage(t), written: taskmocks.NewCommentStorage(t), codex: runmocks.NewCodexWorked(t),
		tasks: taskmocks.NewStorage(t), deliveries: deliverymocks.NewStorage(t),
		comments: map[bson.ObjectID][]*taskmodel.Comment{},
	}
	d.runners.EXPECT().FindActive(mock.Anything).RunAndReturn(func(ctx context.Context) ([]*model.Runner, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.person = actor.OwnerOr(ctx, "")
		return d.machines, nil
	}).Maybe()
	d.written.EXPECT().FindByTaskID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) ([]*taskmodel.Comment, error) {
		require.Equal(t, "alice", tenant.Get(ctx))
		return d.comments[id], nil
	}).Maybe()
	d.codex.EXPECT().CodexWorked(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, []bson.ObjectID) ([]bson.ObjectID, error) {
		return d.worked, nil
	}).Maybe()
	d.tasks.EXPECT().FindByParentID(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Task, error) {
		return d.subs, nil
	}).Maybe()
	d.deliveries.EXPECT().ByTasks(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, []bson.ObjectID) ([]deliverymodel.Delivery, error) {
		return d.merged, nil
	}).Maybe()
	return d
}
