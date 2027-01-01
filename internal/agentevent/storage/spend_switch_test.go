//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// The spend of one task asked alone is cut by the claim its session went on with.
func TestMongoStorage_TheTaskBeforeASwitchReadsTheNextClaim(t *testing.T) {
	t.Parallel()
	store := storage.NewMongoStorage(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "u1")
	first, second := bson.NewObjectID(), bson.NewObjectID()
	at := base.Add(10 * time.Minute)
	require.NoError(t, store.BindInterval(ctx, "s1", model.Binding{TaskID: first, TaskKey: "DEMO-1"}, base))
	require.NoError(t, store.BindInterval(ctx, "s1", model.Binding{TaskID: second, TaskKey: "DEMO-2"}, at))

	for task, want := range map[bson.ObjectID]bool{first: false, second: true} {
		ivs, err := store.SpendIntervals(ctx, []bson.ObjectID{task})
		require.NoError(t, err)
		require.Len(t, ivs, 1)
		assert.Equal(t, want, ivs[0].Covers(at.Add(-time.Second)))
		assert.Equal(t, !want, ivs[0].Covers(at.Add(-time.Minute)))
	}
}
