//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// Two creates of the task of one finding at once: one is stored, the other refused, and
// the finding's task is found, also after it was deleted. Other tasks are not touched by
// the index, and another tenant has its own.
func TestTasks_OneTaskPerSecurityFinding(t *testing.T) {
	t.Parallel()
	_, store := packageTasks(t)
	aliceID, bobID := runTenant("alice"), runTenant("bob")
	alice, bob := tenant.Set(context.Background(), aliceID), tenant.Set(context.Background(), bobID)
	project, finding := bson.NewObjectID(), bson.NewObjectID()
	mk := func(ctx context.Context, tenantID string, n int, f *bson.ObjectID) error {
		return store.Create(ctx, &model.Task{ID: bson.NewObjectID(), TenantID: tenantID, ProjectID: project, Number: int64(n), Key: fmt.Sprintf("DEMO-%d", n), Title: "x", Status: model.StatusTodo, SecFinding: f})
	}

	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { errs[i] = mk(alice, aliceID, i+1, &finding) })
	}
	wg.Wait()
	assert.ElementsMatch(t, []bool{true, false}, []bool{errs[0] == nil, errs[1] == nil}, "one create wins: %v", errs)

	got, err := store.FindBySecFinding(alice, project, finding)
	require.NoError(t, err)
	require.NoError(t, store.SoftDelete(alice, got.ID))
	again, err := store.FindBySecFinding(alice, project, finding)
	require.NoError(t, err, "a deleted task is still the finding's task")
	assert.Equal(t, got.Key, again.Key)
	assert.Error(t, mk(alice, aliceID, 5, &finding), "no second task after the first was deleted")

	require.NoError(t, mk(alice, aliceID, 6, nil))
	require.NoError(t, mk(alice, aliceID, 7, nil), "tasks without a finding are many")
	require.NoError(t, mk(bob, bobID, 1, &finding), "another tenant")
	_, err = store.FindBySecFinding(alice, project, bson.NewObjectID())
	assert.ErrorIs(t, err, task.ErrTaskNotFound)
}

// The scan seeds its tier over the prediction that started when
// the task was made: that run's write is refused, before or after the seed.
func TestTasks_TheScansTierOutlivesTheAutomaticRun(t *testing.T) {
	t.Parallel()
	_, store := packageTasks(t)
	tid := runTenant(t.Name())
	ctx := tenant.Set(context.Background(), tid)
	for i, autoFirst := range []bool{false, true} {
		tk := &model.Task{ID: bson.NewObjectID(), TenantID: tid, ProjectID: bson.NewObjectID(), Number: int64(i + 1), Key: fmt.Sprintf("DEMO-%d", i+1), Title: "x", Status: model.StatusTodo}
		require.NoError(t, store.Create(ctx, tk))
		auto, scan := bson.NewObjectID().Hex(), bson.NewObjectID().Hex()
		ok, err := store.MarkPredictionStarted(ctx, tk.ID, auto)
		require.NoError(t, err)
		require.True(t, ok)
		guess := func(gen, name string) bool {
			wrote, err := store.ApplyPredictedIfNewer(ctx, tk.ID, gen, &tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{name}})
			require.NoError(t, err)
			return wrote
		}
		if autoFirst {
			assert.True(t, guess(auto, "fix"))
		}
		ok, err = store.ApplySeed(ctx, tk.ID, scan, &tasktier.Change{Kind: tasktier.KindPredicted, Names: []string{"security"}, Reason: tasktier.SeedReason})
		require.NoError(t, err)
		require.True(t, ok)
		if !autoFirst {
			assert.False(t, guess(auto, "fix"), "the older run may not write")
		}
		got, err := store.FindByID(ctx, tk.ID)
		require.NoError(t, err)
		assert.Equal(t, "security", got.Tier.Predicted, "auto first: %v", autoFirst)
	}
}
