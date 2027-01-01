package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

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
