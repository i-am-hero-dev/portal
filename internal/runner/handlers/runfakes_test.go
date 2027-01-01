package handlers_test

import (
	"context"
	"sync"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/mocks"
	svcmocks "iamhero.dev/internal/runner/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// taskBook holds tasks by id per tenant; store is the mock that serves them.
type taskBook struct {
	store *svcmocks.Tasks
	mu    sync.Mutex
	by    map[string]*taskmodel.Task // tenant/id -> task
}

func newTaskBook(t *testing.T) *taskBook {
	t.Helper()
	b := &taskBook{store: svcmocks.NewTasks(t), by: map[string]*taskmodel.Task{}}
	b.store.EXPECT().GetByID(anything, anything).RunAndReturn(b.read).Maybe()
	return b
}

// add creates a task of alice, the tenant of every test here.
func (b *taskBook) add(key string) *taskmodel.Task {
	const tenantID = "alice"
	b.mu.Lock()
	defer b.mu.Unlock()
	t := &taskmodel.Task{ID: bson.NewObjectID(), Key: key, TenantID: tenantID, Tags: []taskmodel.TagPair{{Key: "agent"}}}
	b.by[tenantID+"/"+t.ID.Hex()] = t
	return t
}

func (b *taskBook) read(ctx context.Context, id string) (*taskmodel.Task, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if t, ok := b.by[tenant.MustGet(ctx)+"/"+id]; ok {
		cp := *t
		return &cp, nil
	}
	return nil, errx.NotFound("task not found")
}

// claim makes somebody hold a task of alice.
func (b *taskBook) claim(id string, c *taskmodel.Claim) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.by["alice/"+id].Claim = c
}

// lateTasks reads the book that is there at the call: the env is built after the setup.
func lateTasks(t *testing.T, b **taskBook) *svcmocks.Tasks {
	t.Helper()
	m := svcmocks.NewTasks(t)
	m.EXPECT().GetByID(anything, anything).RunAndReturn(func(ctx context.Context, id string) (*taskmodel.Task, error) {
		return (*b).read(ctx, id)
	}).Maybe()
	return m
}

// everyTaskAvailable never holds a task back.
func everyTaskAvailable(t *testing.T) *svcmocks.Availability {
	t.Helper()
	m := svcmocks.NewAvailability(t)
	m.EXPECT().Available(anything, anything).Return(true, nil).Maybe()
	return m
}

// quietWorkflows takes every start and signal.
func quietWorkflows(t *testing.T) *mocks.Workflows {
	t.Helper()
	m := mocks.NewWorkflows(t)
	m.EXPECT().StartRun(anything, anything).Return(nil).Maybe()
	m.EXPECT().Signal(anything, anything).Return(nil).Maybe()
	return m
}
