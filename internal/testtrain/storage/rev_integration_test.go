//go:build integration

package storage_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

// Asking for a plan and beginning one raise the revision of the task, so a write decided
// by what was read before them is refused.
func TestMongo_AskAndBeginRaiseTheTask(t *testing.T) {
	db, id, tid := dockermongo.PackageDatabase(t), bson.NewObjectID(), "tenant-"+bson.NewObjectID().Hex()
	ctx := tenant.Set(t.Context(), tid)
	trains := testtrain.NewPlans(db)
	require.NoError(t, trains.EnsureIndexes(ctx))
	_, err := db.Collection("tasks").InsertOne(ctx, bson.D{{Key: "_id", Value: id}, {Key: "tenantID", Value: tid}, {Key: "rev", Value: 1}})
	require.NoError(t, err)
	rev := func() int {
		var got struct{ Rev int }
		require.NoError(t, db.Collection("tasks").FindOne(ctx, bson.D{{Key: "_id", Value: id}}).Decode(&got))
		return got.Rev
	}
	_, err = trains.Ask(ctx, tid, id, "{}")
	require.NoError(t, err)
	assert.Equal(t, 2, rev())
	_, err = trains.Begin(ctx, tid, id)
	require.NoError(t, err)
	assert.Equal(t, 3, rev())
}
