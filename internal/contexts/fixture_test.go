package contexts_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/contexts"
	"iamhero.dev/internal/contexts/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type fixture struct {
	store *mocks.Registry
	rows  *mocks.Rows
	tasks *mocks.Tasks
	svc   *contexts.Service
	ctx   context.Context // an agent of tenant t1
}

func setup(t *testing.T) fixture {
	t.Helper()
	f := fixture{store: mocks.NewRegistry(t), rows: mocks.NewRows(t), tasks: mocks.NewTasks(t)}
	f.svc = contexts.NewServiceOn(f.store, f.rows, f.tasks)
	f.ctx = actor.Set(tenant.Set(context.Background(), "t1"), actor.Actor{ID: "tok", Type: actor.TypeAgent})
	return f
}

// found states that the next lookup of c.Name returns a copy of c.
func (f fixture) found(c contexts.Context) {
	f.store.EXPECT().Find(mock.Anything, c.Name).Return(&c, nil).Once()
}

// missing states that the next lookup of name finds nothing.
func (f fixture) missing(name string) {
	f.store.EXPECT().Find(mock.Anything, name).Return(nil, errx.NotFound("no context "+name)).Once()
}

// listed states what the next read of all contexts returns.
func (f fixture) listed(all ...contexts.Context) {
	f.store.EXPECT().List(mock.Anything).Return(all, nil).Once()
}

// inserted expects one insert and returns where the stored context lands.
func (f fixture) inserted() *contexts.Context {
	got := &contexts.Context{}
	f.store.EXPECT().Insert(mock.Anything, mock.Anything).
		Run(func(_ context.Context, c *contexts.Context) { *got = *c }).Return(nil).Once()
	return got
}

// described expects one description write and returns what was written.
func (f fixture) described() *contexts.Context {
	got := &contexts.Context{}
	f.store.EXPECT().Describe(mock.Anything, mock.Anything).
		Run(func(_ context.Context, c *contexts.Context) { *got = *c }).Return(nil).Once()
	return got
}

var (
	computer = contexts.Context{Name: "computer", Description: "work at a computer with the dev tools"}
	phone    = contexts.Context{Name: "phone", Description: "calls made on the phone, away from a desk"}
)
