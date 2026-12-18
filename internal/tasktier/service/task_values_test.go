package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/internal/tasktier/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// memSets keeps the user's set in memory; there are no project sets.
type memSets struct {
	user     *tasktier.UserRow
	gates    bool
	failUser bool // reading the user's set fails
}

func (m *memSets) User(context.Context) (*tasktier.UserRow, error) {
	if m.failUser {
		return nil, errors.New("sets are down")
	}
	if m.user == nil {
		return nil, tasktier.ErrNotFound
	}
	return m.user, nil
}
func (m *memSets) CreateUserIfAbsent(_ context.Context, s tasktier.Set) (*tasktier.UserRow, error) {
	m.user = &tasktier.UserRow{Tiers: s}
	return m.user, nil
}
func (m *memSets) PutUser(_ context.Context, s tasktier.Set) error {
	m.user = &tasktier.UserRow{Tiers: s}
	return nil
}
func (m *memSets) Project(context.Context, bson.ObjectID) (*tasktier.ProjectRow, error) {
	if !m.gates {
		return nil, tasktier.ErrNotFound
	}
	return &tasktier.ProjectRow{Gates: true}, nil
}
func (m *memSets) PutProjectSet(context.Context, bson.ObjectID, tasktier.Set) error { return nil }
func (m *memSets) ClearProjectSet(context.Context, bson.ObjectID) error             { return nil }
func (m *memSets) DeleteProject(context.Context, bson.ObjectID) error               { m.gates = false; return nil }
func (m *memSets) SetGates(_ context.Context, _ bson.ObjectID, on bool) error {
	m.gates = on
	return nil
}
func (m *memSets) EnsureIndexes(context.Context) error { return nil }

type noReads struct{}

func (noReads) Get(context.Context, bson.ObjectID) (*tasktier.RepoRead, error) {
	return nil, tasktier.ErrNotFound
}
func (noReads) Put(context.Context, *tasktier.RepoRead) error { return nil }
func (noReads) Delete(context.Context, bson.ObjectID) error   { return nil }
func (noReads) Invalidate(context.Context, string) error      { return nil }
func (noReads) EnsureIndexes(context.Context) error           { return nil }

type repoName string

func (r repoName) ProjectRepo(context.Context, bson.ObjectID) (string, error) { return string(r), nil }

// memTasks records the writes the service makes.
type memTasks struct {
	changes []tasktier.Change
	actual  tasktier.Actual // the stored actual, to play the once-only guard
}

func (m *memTasks) ApplyTier(_ context.Context, _ bson.ObjectID, ch *tasktier.Change, a *tasktier.Actual) error {
	m.changes = append(m.changes, *ch)
	if a != nil {
		m.actual = *a
	}
	return nil
}

// ApplyActualFree writes only while the stored actual has no generation.
func (m *memTasks) ApplyActualFree(_ context.Context, _ bson.ObjectID, ch *tasktier.Change, a *tasktier.Actual) (bool, error) {
	if m.actual.Gen != "" {
		return false, nil
	}
	m.changes = append(m.changes, *ch)
	m.actual = *a
	return true, nil
}

// ApplyActualOnce writes only while the stored actual is the pending one of gen.
func (m *memTasks) ApplyActualOnce(_ context.Context, _ bson.ObjectID, gen string, ch *tasktier.Change, a *tasktier.Actual) (bool, error) {
	if m.actual.State != tasktier.StatePending || m.actual.Gen != gen {
		return false, nil
	}
	a.Gen = gen
	m.changes = append(m.changes, *ch)
	m.actual = *a
	return true, nil
}

func newValueSvc(t *testing.T, repo string) (*service.Service, *memTasks, *model.Task, *memSets) {
	t.Helper()
	sets, tasks := &memSets{}, &memTasks{}
	svc, err := service.New(service.Config{Sets: sets, Reads: noReads{}, Repos: repoName(repo), Tasks: tasks, Logger: zap.NewNop()})
	require.NoError(t, err)
	return svc, tasks, &model.Task{ID: bson.NewObjectID(), TenantID: "u1", ProjectID: bson.NewObjectID()}, sets
}

func ctxAs(typ actor.Type) context.Context {
	return actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: "x", Type: typ, Name: "n"})
}

// S1: an agent (or the system) cannot write the owner's value; nothing is stored.
func TestSetOwner_AgentForbidden(t *testing.T) {
	for _, typ := range []actor.Type{actor.TypeAgent, actor.TypeSystem} {
		svc, tasks, task, _ := newValueSvc(t, "o/r")
		err := svc.SetOwner(ctxAs(typ), task, "fix", "")
		require.Error(t, err)
		assert.Equal(t, 403, errx.HTTPStatus(err))
		assert.Empty(t, tasks.changes)
		assert.Nil(t, task.Tier)
	}
}

// S2: only names of the set in force; the refusal lists the allowed names.
func TestSetOwner_OnlyActiveNames(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	err := svc.SetOwner(ctxAs(actor.TypeUser), task, "cicd", "")
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Contains(t, err.Error(), "fix, addition, multi, security, infra, runtime, contract")
	assert.Empty(t, tasks.changes)
}

func TestSetOwner_NoRepoNoTier(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "")
	err := svc.SetOwner(ctxAs(actor.TypeUser), task, "fix", "")
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Empty(t, tasks.changes)
}

// S3: the owner's value wins over predicted and a complete actual, also when
// it is lower, and the history records the source and version of the set.
func TestSetOwner_WinsAndIsRecorded(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	task.Tier = &tasktier.Values{Predicted: "addition", Actual: tasktier.Actual{State: tasktier.StateComplete, Names: []string{"contract"}}}
	require.NoError(t, svc.SetOwner(ctxAs(actor.TypeUser), task, "fix", "false alarm"))

	v, err := svc.TaskView(ctxAs(actor.TypeUser), task)
	require.NoError(t, err)
	assert.Equal(t, []string{"fix"}, v.Effective.Names)
	assert.Equal(t, tasktier.FromOwner, v.Effective.From)

	require.Len(t, tasks.changes, 1)
	ch := tasks.changes[0]
	assert.Equal(t, tasktier.KindOwner, ch.Kind)
	assert.Equal(t, tasktier.ByUser, ch.By)
	assert.Equal(t, "user", ch.Source)
	assert.Equal(t, tasktier.Builtin().Version(), ch.Version)
	assert.Equal(t, "false alarm", ch.Reason)
	assert.False(t, ch.At.IsZero())
}

func TestSetOwner_SameValueAndClear(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	task.Tier = &tasktier.Values{Owner: "fix"}
	ctx := ctxAs(actor.TypeUser)
	require.NoError(t, svc.SetOwner(ctx, task, "fix", ""))
	assert.Empty(t, tasks.changes, "unchanged value writes nothing")
	require.NoError(t, svc.SetOwner(ctx, task, "", ""))
	require.Len(t, tasks.changes, 1)
	assert.Empty(t, tasks.changes[0].Names)
	assert.Empty(t, task.Tier.Owner)
}

// S8: the same names under a new set version are still a new history entry.
func TestRecordActual_SameNamesNewVersionRecorded(t *testing.T) {
	svc, tasks, task, sets := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeUser)
	a := tasktier.Actual{State: tasktier.StateComplete, Names: []string{"contract"}, SHAs: []string{"abc"}}
	require.NoError(t, svc.RecordActual(ctx, task, a, "review"))
	first := task.Tier.Actual.Version

	changed := tasktier.Builtin()
	changed[0].Describe = "A different description."
	require.NoError(t, sets.PutUser(ctx, changed))
	require.NoError(t, svc.RecordActual(ctx, task, a, "review"))

	require.Len(t, tasks.changes, 2)
	assert.NotEqual(t, first, task.Tier.Actual.Version)
	assert.Equal(t, task.Tier.Actual.Version, tasks.changes[1].Version)
	assert.Equal(t, tasktier.BySystem, tasks.changes[1].By)
	assert.Len(t, task.Tier.History, 2)
}

// S4/S7 through the service: actual wins, unavailable is unknown.
func TestTaskView_ActualAndUnavailable(t *testing.T) {
	svc, _, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeUser)
	task.Tier = &tasktier.Values{Predicted: "fix"}
	require.NoError(t, svc.RecordActual(ctx, task, tasktier.Actual{State: tasktier.StateUnavailable}, "diff unreadable"))
	v, err := svc.TaskView(ctx, task)
	require.NoError(t, err)
	assert.False(t, v.Effective.Known)

	require.NoError(t, svc.RecordActual(ctx, task, tasktier.Actual{State: tasktier.StateComplete, Names: []string{"contract"}}, "review"))
	v, err = svc.TaskView(ctx, task)
	require.NoError(t, err)
	assert.Equal(t, []string{"contract"}, v.Effective.Names)
	assert.True(t, v.Effective.Flags.PersonCheck)
	assert.True(t, v.Effective.Mismatch)
}
