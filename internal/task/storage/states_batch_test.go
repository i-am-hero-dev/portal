//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// The tasks a runner's folders name are one command, by key and by id together.
func TestFindTaskStates_150TasksInOneCommand(t *testing.T) {
	t.Parallel()
	_, store := packageTasks(t)
	tid := runTenant(t.Name())
	ctx := tenant.Set(context.Background(), tid)
	var keys []string
	var ids []bson.ObjectID
	for i := range 150 {
		row := &model.Task{TenantID: tid, ProjectID: bson.NewObjectID(), Key: fmt.Sprintf("DEMO-%d", i+1), Status: model.StatusDone}
		require.NoError(t, store.Create(ctx, row))
		if i == 0 {
			ids = append(ids, row.ID)
		} else {
			keys = append(keys, row.Key)
		}
	}
	counted, stats := mg.WithOpStats(ctx)
	got, err := store.FindTaskStates(counted, keys, ids)
	require.NoError(t, err)
	require.Len(t, got, 150)
	require.EqualValues(t, 1, stats.Ops())
}
