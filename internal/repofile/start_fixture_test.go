package repofile_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	temporalmocks "go.temporal.io/sdk/mocks"

	"iamhero.dev/internal/repofile"
	"iamhero.dev/internal/repofile/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// down is a starter whose Temporal does meanwhile and then fails.
type down struct {
	start *repofile.Starter
	store *mocks.StartStore
	tasks *mocks.Tasks
	ctx   context.Context
	id    bson.ObjectID
	// signal is the failing start, linked what the task links right now.
	signal *mock.Call
	linked []model.Link
}

func noTemporal(t *testing.T, meanwhile func()) *down {
	t.Helper()
	tc := temporalmocks.NewClient(t)
	call := tc.On("SignalWithStartWorkflow", mock.Anything, mock.Anything, mock.Anything, mock.Anything,
		mock.Anything, mock.Anything, mock.Anything).Return(nil, errors.New("temporal is down")).Once()
	if meanwhile != nil {
		call.Run(func(mock.Arguments) { meanwhile() })
	}
	d := &down{signal: call, store: mocks.NewStartStore(t), tasks: mocks.NewTasks(t), ctx: tenant.Set(context.Background(), "alice"), id: bson.NewObjectID()}
	d.start = &repofile.Starter{TC: tc, Queue: "q", Store: d.store, Tasks: d.tasks}
	return d
}

// looks expects one look at the task, which sees what it links at that moment.
func (d *down) looks() *mock.Call {
	return d.tasks.EXPECT().FindByID(mock.Anything, d.id).
		RunAndReturn(func(context.Context, bson.ObjectID) (*model.Task, error) {
			return &model.Task{ID: d.id, Links: d.linked}, nil
		}).Once()
}

// drops expects a Keep of no file, in a live context; the task links then while it runs.
func (d *down) drops(then ...model.Link) *mock.Call {
	return d.store.EXPECT().Keep(mock.MatchedBy(func(ctx context.Context) bool { return ctx.Err() == nil }), d.id,
		mock.MatchedBy(func(links []string) bool { return len(links) == 0 })).
		Run(func(context.Context, bson.ObjectID, []string) { d.linked = then }).Return(nil).Once()
}

// forgets expects the added link to lose its old answer.
func (d *down) forgets(path string) *mock.Call {
	return d.store.EXPECT().Forget(mock.Anything, d.id, []string{key(path)}).Return(nil).Once()
}

// notes expects one "did not start" note for the link.
func (d *down) notes(path string) *mock.Call {
	return d.store.EXPECT().Note(mock.Anything, mock.MatchedBy(func(f *repofile.File) bool {
		return f.TaskID == d.id && f.Link == key(path) && f.NotStarted && f.Problem != ""
	})).Return(nil).Once()
}
