package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// A context with no actor is not the owner: the write is refused (403) and
// nothing is stored. Only the session middleware's explicit user may write.
func TestSetOwner_NoActorForbidden(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	err := svc.SetOwner(tenant.Set(context.Background(), "u1"), task, "fix", "")
	require.Error(t, err)
	assert.Equal(t, 403, errx.HTTPStatus(err))
	assert.Empty(t, tasks.changes)
	assert.Nil(t, task.Tier)
}

// The version of an actual is the one the names were computed under, even
// when the active set has changed since: the history must not relabel it.
func TestRecordActual_KeepsCallerVersion(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	a := tasktier.Actual{State: tasktier.StateComplete, Names: []string{"fix"}, Version: "computed-under-v1"}
	require.NoError(t, svc.RecordActual(ctxAs(actor.TypeUser), task, a, "review"))

	require.Len(t, tasks.changes, 1)
	assert.Equal(t, "computed-under-v1", tasks.changes[0].Version)
	assert.Equal(t, "computed-under-v1", task.Tier.Actual.Version)
	assert.NotEqual(t, tasktier.Builtin().Version(), tasks.changes[0].Version)
}

// A retried write of the same actual adds no second history entry; a new sha
// does.
func TestRecordActual_RetryIsSkipped(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeSystem)
	a := tasktier.Actual{State: tasktier.StateComplete, Names: []string{"fix"}, SHAs: []string{"abc"}}
	require.NoError(t, svc.RecordActual(ctx, task, a, "review"))
	require.NoError(t, svc.RecordActual(ctx, task, a, "review"))
	assert.Len(t, tasks.changes, 1)

	a.SHAs = []string{"def"}
	require.NoError(t, svc.RecordActual(ctx, task, a, "review"))
	assert.Len(t, tasks.changes, 2)
}

// Names are kept only for a complete read, and the state must be one of the
// four known ones.
func TestRecordActual_StateRules(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeSystem)
	require.NoError(t, svc.RecordActual(ctx, task, tasktier.Actual{State: tasktier.StateUnavailable, Names: []string{"fix"}}, "partial"))
	assert.Empty(t, task.Tier.Actual.Names)
	assert.Empty(t, tasks.changes[0].Names)

	err := svc.RecordActual(ctx, task, tasktier.Actual{State: "half"}, "bad")
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Len(t, tasks.changes, 1)
}

// A retry of an unnormalised call adds no second entry: the input is
// normalised (state, names, version) before it is compared with the last
// entry, which holds the normalised form.
func TestRecordActual_RetryOfUnnormalisedInputIsSkipped(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeSystem)
	for _, a := range []tasktier.Actual{
		{State: tasktier.StateUnavailable, Names: []string{"fix"}},
		{State: "", Names: []string{"fix"}},
		{State: tasktier.StateComplete, Names: []string{" fix ", "fix", "contract"}},
	} {
		before := len(tasks.changes)
		require.NoError(t, svc.RecordActual(ctx, task, a, "review"))
		require.NoError(t, svc.RecordActual(ctx, task, a, "review"))
		assert.Equal(t, before+1, len(tasks.changes), "state %q written once", a.State)
	}
	assert.Equal(t, []string{"contract", "fix"}, task.Tier.Actual.Names)
}

// A complete read classified under the set in force may name only its tiers;
// one made under an older set cannot be checked and is kept.
func TestRecordActual_NamesMustBeInTheClassificationSet(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeSystem)
	err := svc.RecordActual(ctx, task, tasktier.Actual{State: tasktier.StateComplete, Names: []string{"nonsense"}}, "review")
	require.Error(t, err)
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Empty(t, tasks.changes)

	older := tasktier.Actual{State: tasktier.StateComplete, Names: []string{"gone"}, Version: "older-set"}
	require.NoError(t, svc.RecordActual(ctx, task, older, "review"))
	assert.Len(t, tasks.changes, 1)
}

// The names in force are read from the projects: a project with no repo has
// none, repeated names count once.
func TestProjectTierNames(t *testing.T) {
	svc, _, _, _ := newValueSvc(t, "o/r")
	names, _, err := svc.ProjectTierNames(tenant.Set(context.Background(), "u1"), []bson.ObjectID{bson.NewObjectID(), bson.NewObjectID()})
	require.NoError(t, err)
	assert.Equal(t, tasktier.Builtin().Names(), names)

	noRepo, _, _, _ := newValueSvc(t, "")
	names, _, err = noRepo.ProjectTierNames(tenant.Set(context.Background(), "u1"), []bson.ObjectID{bson.NewObjectID()})
	require.NoError(t, err)
	assert.Empty(t, names)
}

// The tier of a reader is stored by the write that is bound to its text, and a refused
// write changes nothing.
func TestRecordReadTier(t *testing.T) {
	svc, tasks, task, _ := newValueSvc(t, "o/r")
	ctx := ctxAs(actor.TypeAgent)
	_, err := svc.RecordReadTier(ctx, task, "g1", "no-such-tier", "")
	require.Error(t, err)
	assert.Empty(t, tasks.changes)
	ok, err := svc.RecordReadTier(ctx, task, "g1", "fix", "corrected")
	require.NoError(t, err)
	assert.False(t, ok)
	assert.Nil(t, task.Tier)
	ok, err = svc.RecordReadTier(ctx, task, "g1", "fix", "corrected")
	require.NoError(t, err)
	assert.True(t, ok)
	assert.Equal(t, "fix", task.Tier.Predicted)
	assert.Equal(t, tasktier.KindPredicted, tasks.changes[1].Kind)
}
