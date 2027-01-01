package service_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	eventmocks "iamhero.dev/internal/event/mocks"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/project"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

const alice, bob = "alice", "bob"

func as(user string) context.Context {
	return actor.Set(tenant.Set(context.Background(), user), actor.Actor{ID: user, Type: actor.TypeUser})
}

// board is what the service under test reads and writes: the records behind
// mocks of its storages. Like the database it hands out copies, hides what
// another tenant owns and refuses a save of a task that was written since.
type board struct {
	t        *testing.T
	store    *mocks.Storage
	projects *projectmocks.Storage
	events   []*eventmodel.Event // of the newest service, without b.svc
	heard    *eventmocks.Publisher
	writes   int // of any task, by any method

	rows    map[bson.ObjectID][]byte
	order   []bson.ObjectID
	owned   map[bson.ObjectID]*projectmodel.Project
	numbers map[bson.ObjectID]int64

	// What a test puts between the service and the records; nil does nothing.
	update func(ctx context.Context, t *model.Task, write func() error) error
	create func(ctx context.Context, t *model.Task, write func() error) error
	count  func() error

	svc *service.TaskService // over the records as they are
}

func newBoard(t *testing.T) *board {
	t.Helper()
	b := &board{t: t, rows: map[bson.ObjectID][]byte{}, owned: map[bson.ObjectID]*projectmodel.Project{}, numbers: map[bson.ObjectID]int64{}}
	b.store, b.projects = mocks.NewStorage(t), projectmocks.NewStorage(t)
	b.wireReads()
	b.wireWrites()
	b.projects.EXPECT().FindByID(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID) (*projectmodel.Project, error) {
		if p := b.owned[id]; p != nil && p.TenantID == tenant.Get(ctx) {
			return p, nil
		}
		return nil, project.ErrProjectNotFound
	}).Maybe()
	b.svc = b.service()
	b.heard = nil
	return b
}

// service is another task service over the same records. Its events are kept;
// what b.svc publishes is not.
func (b *board) service() *service.TaskService {
	b.t.Helper()
	trail, pub := auditmocks.NewService(b.t), b.publisher()
	trail.EXPECT().Insert(mock.Anything, mock.Anything).Maybe()
	svc, err := service.New(service.Config{Storage: b.store, ProjectStorage: b.projects, Publisher: pub, AuditService: trail, Logger: zap.NewNop()})
	require.NoError(b.t, err)
	b.heard = pub
	return svc
}

// publisher keeps what the newest service publishes.
func (b *board) publisher() *eventmocks.Publisher {
	pub := eventmocks.NewPublisher(b.t)
	pub.EXPECT().Publish(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, e *eventmodel.Event) error {
		if b.heard == pub {
			b.events = append(b.events, e)
		}
		return nil
	}).Maybe()
	return pub
}

func (b *board) project(user string) *projectmodel.Project {
	p := &projectmodel.Project{ID: bson.NewObjectID(), TenantID: user, Key: "DEMO"}
	b.owned[p.ID] = p
	return p
}

// row is a copy of a stored task, nil when the caller cannot see it.
func (b *board) row(ctx context.Context, id bson.ObjectID) *model.Task {
	raw, ok := b.rows[id]
	if !ok {
		return nil
	}
	out := &model.Task{}
	require.NoError(b.t, bson.Unmarshal(raw, out))
	if out.TenantID != tenant.Get(ctx) || out.DeletedAt != nil {
		return nil
	}
	return out
}

func (b *board) put(t *model.Task) {
	raw, err := bson.Marshal(t)
	require.NoError(b.t, err)
	if _, ok := b.rows[t.ID]; !ok {
		b.order = append(b.order, t.ID)
	}
	b.rows[t.ID] = raw
}

// change is an update of one field set, which moves the revision.
func (b *board) change(ctx context.Context, id bson.ObjectID, f func(*model.Task) error) error {
	t := b.row(ctx, id)
	if t == nil {
		return task.ErrTaskNotFound
	}
	if err := f(t); err != nil {
		return err
	}
	t.Rev++
	b.writes++
	b.put(t)
	return nil
}

func (b *board) children(ctx context.Context, parentID bson.ObjectID) []*model.Task {
	var out []*model.Task
	for _, id := range b.order {
		if t := b.row(ctx, id); t != nil && t.ParentTaskID != nil && *t.ParentTaskID == parentID {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(x, y *model.Task) int { return x.DependencyOrder - y.DependencyOrder })
	return out
}

func (b *board) add(svc task.Service, in *task.CreateInput) *model.Task {
	b.t.Helper()
	made, err := svc.Create(as(alice), in)
	require.NoError(b.t, err)
	return made
}

func (b *board) read(id bson.ObjectID) *model.Task {
	b.t.Helper()
	got := b.row(as(alice), id)
	require.NotNil(b.t, got)
	return got
}

var errKeyTaken = errx.Conflict("the task key is already taken")
