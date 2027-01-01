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

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// Two tasks for one finding of a verdict at once: one is stored. It is found also when it
// is cancelled or deleted, and never by another tenant. A task takes no finding over that
// another one holds, and tasks without findings are many.
func TestFiledPoints_OneTask(t *testing.T) {
	t.Parallel()
	_, store := packageTasks(t)
	alice, bob := tenant.Set(context.Background(), runTenant("alice")), tenant.Set(context.Background(), runTenant("bob"))
	project := bson.NewObjectID()
	mk := func(ctx context.Context, n int, points ...string) (*model.Task, error) {
		tk := &model.Task{ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), ProjectID: project, Number: int64(n), Key: fmt.Sprintf("DEMO-%d", n), Title: "x", Status: model.StatusTodo, FiledPoints: points}
		return tk, store.Create(ctx, tk)
	}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Go(func() { _, errs[i] = mk(alice, i+1, "run1/a", "run1/b") })
	}
	wg.Wait()
	assert.ElementsMatch(t, []bool{true, false}, []bool{errs[0] == nil, errs[1] == nil}, "one create wins: %v", errs)
	for _, err := range errs {
		if err != nil {
			assertFiledTwice(t, err)
		}
	}

	found, err := store.FindByFiledPoints(alice, []string{"run1/b", "run1/c"})
	require.NoError(t, err)
	require.Len(t, found, 1)
	first := found[0]
	for _, keys := range [][]string{{"run1/c"}, {"run1/"}, {"run1"}, {"RUN1/a"}, {}} {
		none, ferr := store.FindByFiledPoints(alice, keys)
		require.NoError(t, ferr)
		assert.Empty(t, none, "%v", keys)
	}
	none, err := store.FindByFiledPoints(bob, []string{"run1/a"})
	require.NoError(t, err)
	assert.Empty(t, none, "another tenant")

	for n := 5; n < 7; n++ {
		_, err = mk(alice, n)
		require.NoError(t, err, "without findings")
	}
	_, err = mk(bob, 1, "run1/a")
	require.NoError(t, err, "another tenant has its own")
	other, err := mk(alice, 7, "run2/a")
	require.NoError(t, err)
	other.FiledPoints = []string{"run2/a", "run1/a"}
	assertFiledTwice(t, store.Update(alice, other))

	first.FiledPoints, first.Status = append(first.FiledPoints, "run1/c"), model.StatusCancelled
	require.NoError(t, store.Update(alice, first))
	require.NoError(t, store.SoftDelete(alice, first.ID))
	found, err = store.FindByFiledPoints(alice, []string{"run1/c", "run2/a"})
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Equal(t, "DEMO-7", found[0].Key, "the newest first")
	assert.Equal(t, first.Key, found[1].Key)
}

// assertFiledTwice: the write was refused for the finding, not for the key of the task.
func assertFiledTwice(t *testing.T, err error) {
	t.Helper()
	var refused *errx.Error
	require.ErrorAs(t, err, &refused)
	assert.Equal(t, errx.KindConflict, refused.Kind())
	assert.ErrorContains(t, err, "has this review finding already")
}
