//go:build integration

package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/tasktier"
)

// projects makes n projects: every third has its own set, every fifth its
// gates on, and all a stored read of the repo file.
func (e *env) projects(t *testing.T, n int) []bson.ObjectID {
	t.Helper()
	_, err := e.svc.Active(e.ctx, e.pid) // the first read ever also creates the user's set
	require.NoError(t, err)
	ids := make([]bson.ObjectID, n)
	for i := range ids {
		ids[i] = bson.NewObjectID()
		if i%3 == 0 {
			_, err := e.svc.SaveProject(e.ctx, ids[i], goodFile)
			require.NoError(t, err)
		}
		if i%5 == 0 {
			require.NoError(t, e.svc.SetGates(e.ctx, ids[i], true))
		}
		e.refresh(ids[i])
	}
	return ids
}

// resolveList is what a list render does for its projects, and how many storage
// calls it took.
func (e *env) resolveList(t *testing.T, ids []bson.ObjectID) (actives map[bson.ObjectID]tasktier.Active, ops int64) {
	t.Helper()
	ctx, calls := withOps(tasktier.WithRenderMemo(e.ctx))
	_, _, err := e.svc.ProjectTierNames(ctx, ids)
	require.NoError(t, err)
	actives = map[bson.ObjectID]tasktier.Active{}
	for _, id := range ids {
		a, err := e.svc.Active(ctx, id)
		require.NoError(t, err)
		on, err := e.svc.GatesOnForProject(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, a.Gates, on)
		actives[id] = a
	}
	return actives, calls.Load()
}

func TestPrime_CommandsDoNotGrowWithProjects(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	_, small := e.resolveList(t, e.projects(t, 3))
	_, large := e.resolveList(t, e.projects(t, 30))
	assert.Equal(t, small, large, "tier lookups issue the same commands for 3 and 30 projects")
	assert.LessOrEqual(t, large, int64(4))
}

func TestPrime_BatchAnswersEqualTheSingleLookup(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	ids := e.projects(t, 12)
	batch, _ := e.resolveList(t, ids)
	for _, id := range ids {
		single, err := e.svc.Active(e.ctx, id)
		require.NoError(t, err)
		assert.Equal(t, single.Source, batch[id].Source, id.Hex())
		assert.Equal(t, single.Version, batch[id].Version, id.Hex())
		assert.Equal(t, single.Gates, batch[id].Gates, id.Hex())
		assert.Equal(t, single.Set.Names(), batch[id].Set.Names(), id.Hex())
	}
}

// A page that only asks for the switches pays one command, and the full load
// that follows does not read the tier rows again.
func TestPrimeGates_ReadsOnlyTheSwitches(t *testing.T) {
	e := newEnv(t)
	*e.def, e.repo.content = "acme/app", goodFile
	ids := e.projects(t, 6)
	ctx, calls := withOps(tasktier.WithRenderMemo(e.ctx))
	require.NoError(t, e.svc.PrimeGates(ctx, ids))
	for i, id := range ids {
		on, err := e.svc.GatesOnForProject(ctx, id)
		require.NoError(t, err)
		assert.Equal(t, i%5 == 0, on)
	}
	assert.Equal(t, int64(1), calls.Load())

	_, all := e.resolveList(t, ids)
	require.NoError(t, e.svc.Prime(ctx, ids))
	assert.Equal(t, all, calls.Load(), "both steps together cost what one full load costs")
	a, err := e.svc.Active(ctx, ids[1])
	require.NoError(t, err)
	single, err := e.svc.Active(e.ctx, ids[1])
	require.NoError(t, err)
	assert.Equal(t, single.Version, a.Version)
}
