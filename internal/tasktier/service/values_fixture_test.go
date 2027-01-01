package service_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/mocks"
	"iamhero.dev/internal/tasktier/service"
	svcmocks "iamhero.dev/internal/tasktier/service/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// memSets is a Sets mock over one user row and one switch; there are no project sets.
type memSets struct {
	*mocks.Sets
	mu       sync.Mutex
	user     *tasktier.UserRow
	gates    bool
	failUser bool // reading the user's set fails
}

func newMemSets(t *testing.T) *memSets {
	m := &memSets{Sets: mocks.NewSets(t)}
	on := m.EXPECT()
	on.User(mock.Anything).RunAndReturn(func(context.Context) (*tasktier.UserRow, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.failUser {
			return nil, errors.New("sets are down")
		}
		if m.user == nil {
			return nil, tasktier.ErrNotFound
		}
		return clone(t, m.user), nil
	}).Maybe()
	put := func(s tasktier.Set) *tasktier.UserRow {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.user = clone(t, &tasktier.UserRow{Tiers: s})
		return clone(t, m.user)
	}
	on.CreateUserIfAbsent(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, s tasktier.Set) (*tasktier.UserRow, error) {
		return put(s), nil
	}).Maybe()
	on.PutUser(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, s tasktier.Set) error {
		put(s)
		return nil
	}).Maybe()
	on.Project(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, bson.ObjectID) (*tasktier.ProjectRow, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		if !m.gates {
			return nil, tasktier.ErrNotFound
		}
		return &tasktier.ProjectRow{Gates: true}, nil
	}).Maybe()
	setGates := func(on bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.gates = on
	}
	on.SetGates(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, _ bson.ObjectID, v bool) error {
		setGates(v)
		return nil
	}).Maybe()
	return m
}

// noReads is a repo file cache that never holds a row.
func noReads(t *testing.T) *mocks.Reads {
	m := mocks.NewReads(t)
	m.EXPECT().Get(mock.Anything, mock.Anything).Return(nil, tasktier.ErrNotFound).Maybe()
	return m
}

func repoName(t *testing.T, repo string) *mocks.ProjectRepos {
	m := mocks.NewProjectRepos(t)
	m.EXPECT().ProjectRepo(mock.Anything, mock.Anything).Return(repo, nil).Maybe()
	return m
}

// memTasks records the writes the service makes.
type memTasks struct {
	*mocks.TaskWriter
	*svcmocks.ReadWriter
	mu      sync.Mutex
	changes []tasktier.Change
	actual  tasktier.Actual // the stored actual, to play the once-only guard
}

// take stores a write if the guard lets it through; a nil actual keeps the stored one.
func take(t *testing.T, m *memTasks, guard func() bool, ch *tasktier.Change, a *tasktier.Actual) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !guard() {
		return false
	}
	c := *clone(t, ch)
	c.Names, c.SHAs = slices.Clone(ch.Names), slices.Clone(ch.SHAs)
	m.changes = append(m.changes, c)
	if a != nil {
		m.actual = *clone(t, a)
	}
	return true
}

func newMemTasks(t *testing.T, stored ...tasktier.Actual) *memTasks {
	m := &memTasks{TaskWriter: mocks.NewTaskWriter(t), ReadWriter: svcmocks.NewReadWriter(t)}
	if len(stored) > 0 {
		m.actual = stored[0]
	}
	on := m.TaskWriter.EXPECT()
	on.ApplyTier(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, ch *tasktier.Change, a *tasktier.Actual) error {
			take(t, m, func() bool { return true }, ch, a)
			return nil
		}).Maybe()
	// ApplyActualFree writes only while the stored actual has no generation.
	on.ApplyActualFree(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, ch *tasktier.Change, a *tasktier.Actual) (bool, error) {
			return take(t, m, func() bool { return m.actual.Gen == "" }, ch, a), nil
		}).Maybe()
	// ApplyActualOnce writes only while the stored actual is the pending one of gen.
	on.ApplyActualOnce(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ bson.ObjectID, gen string, ch *tasktier.Change, a *tasktier.Actual) (bool, error) {
			pending := func() bool {
				if m.actual.State != tasktier.StatePending || m.actual.Gen != gen {
					return false
				}
				a.Gen = gen
				return true
			}
			return take(t, m, pending, ch, a), nil
		}).Maybe()
	// The first read prediction is refused, the ones after it are taken.
	m.ReadWriter.EXPECT().ApplyReadPrediction(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, _ *model.Task, _ string, ch *tasktier.Change) (bool, error) {
			take(t, m, func() bool { return true }, ch, nil)
			m.mu.Lock()
			defer m.mu.Unlock()
			return len(m.changes) > 1, nil
		}).Maybe()
	return m
}

func newValueSvc(t *testing.T, repo string) (*service.Service, *memTasks, *model.Task, *memSets) {
	t.Helper()
	sets, tasks := newMemSets(t), newMemTasks(t)
	svc, err := service.New(service.Config{Sets: sets, Reads: noReads(t), Repos: repoName(t, repo), Tasks: tasks, Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc, tasks, &model.Task{ID: bson.NewObjectID(), TenantID: "u1", ProjectID: bson.NewObjectID()}, sets
}

func ctxAs(typ actor.Type) context.Context {
	return actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "x", Type: typ, Name: "n"})
}
