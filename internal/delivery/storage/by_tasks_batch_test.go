//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// The records of many tasks are one command.
func TestByTasks_150TasksInOneCommand(t *testing.T) {
	store := openStore(t)
	ctx := tenant.Set(context.Background(), "alice")
	ids := make([]bson.ObjectID, 150)
	for i := range ids {
		ids[i] = bson.NewObjectID()
		require.NoError(t, store.Save(ctx, &model.Delivery{TaskID: ids[i], TaskKey: "DEMO-1"}))
	}
	counted, stats := mg.WithOpStats(ctx)
	got, err := store.ByTasks(counted, ids)
	require.NoError(t, err)
	require.Len(t, got, 150)
	require.EqualValues(t, 1, stats.Ops())
}
