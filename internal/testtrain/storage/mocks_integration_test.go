//go:build integration

package storage_test

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/testtrain/mocks"
)

// source: every commit needs the one kind.
func source(t *testing.T) *mocks.Source {
	t.Helper()
	m := mocks.NewSource(t)
	kinds := []testtrain.Kind{{Name: "browser", Paths: []string{"**"}, Command: "make e2e", Limit: time.Hour}}
	m.EXPECT().Kinds(mock.Anything, mock.Anything, mock.Anything).Return(kinds, nil).Maybe()
	m.EXPECT().Files(mock.Anything, mock.Anything, mock.Anything).Return([]string{"page.templ"}, true, nil).Maybe()
	return m
}

// deskOf is what a look did to its task.
type deskOf struct {
	t        *taskmodel.Task
	comments []string
}

func (d *deskOf) tasks(t *testing.T) *mocks.Tasks {
	t.Helper()
	m := mocks.NewTasks(t)
	m.EXPECT().Get(mock.Anything, mock.Anything).
		RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) { return d.t, nil }).Maybe()
	m.EXPECT().CommentTests(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(_ context.Context, _, _ bson.ObjectID, body string) error {
			if !slices.Contains(d.comments, body) {
				d.comments = append(d.comments, body)
			}
			return nil
		}).Maybe()
	m.EXPECT().MoveStatusWhile(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		RunAndReturn(func(ctx context.Context, _ *taskmodel.Task, to string, still func(context.Context) (bool, error)) (bool, error) {
			ok, err := still(ctx)
			if ok {
				d.t.Status = to
			}
			return ok, err
		}).Maybe()
	return m
}

// pausing is what happens before a step of the real jobs, once.
type pausing struct{ beforeAdd, beforeLeave func() }

func once(f *func()) {
	if do := *f; do != nil {
		*f = nil
		do()
	}
}

func (p *pausing) add(s *testtrain.Store) func(context.Context, *testtrain.Job) (*testtrain.Job, error) {
	return func(ctx context.Context, j *testtrain.Job) (*testtrain.Job, error) {
		once(&p.beforeAdd)
		return s.Add(ctx, j)
	}
}

func (p *pausing) leave(s *testtrain.Store) func(context.Context, *testtrain.Plan) error {
	return func(ctx context.Context, pl *testtrain.Plan) error {
		once(&p.beforeLeave)
		return s.Leave(ctx, pl)
	}
}

// queue is the store as a planner sees it.
func (p *pausing) queue(t *testing.T, s *testtrain.Store) *mocks.Queue {
	t.Helper()
	m := mocks.NewQueue(t)
	m.EXPECT().Add(mock.Anything, mock.Anything).RunAndReturn(p.add(s)).Maybe()
	m.EXPECT().Of(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.Of).Maybe()
	m.EXPECT().Leave(mock.Anything, mock.Anything).RunAndReturn(p.leave(s)).Maybe()
	return m
}

// results is the store as a look sees it.
func (p *pausing) results(t *testing.T, s *testtrain.Store) *mocks.Results {
	t.Helper()
	m := mocks.NewResults(t)
	m.EXPECT().Add(mock.Anything, mock.Anything).RunAndReturn(p.add(s)).Maybe()
	m.EXPECT().Of(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.Of).Maybe()
	m.EXPECT().Leave(mock.Anything, mock.Anything).RunAndReturn(p.leave(s)).Maybe()
	m.EXPECT().Silent(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.Silent).Maybe()
	m.EXPECT().GiveUp(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.GiveUp).Maybe()
	m.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(s.Get).Maybe()
	return m
}
