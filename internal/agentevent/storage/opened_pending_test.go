//go:build integration

package storage_test

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// A try that was not ended is taken again after a while, by one hook, for the same
// project only; an ended one never.
func TestMongo_OpenedPending(t *testing.T) {
	store := storage.NewMongoStorage(dockermongo.PackageDatabase(t))
	ctx := tenant.Set(t.Context(), "tenant-"+bson.NewObjectID().Hex())
	require.NoError(t, store.EnsureIndexes(ctx))
	now, project := utc.Now(), bson.NewObjectID()
	require.NoError(t, store.TouchChannel(ctx, "new", now))
	mark := func(p bson.ObjectID, tries int) bool {
		first, err := store.MarkOpened(ctx, "new", p, now.Add(agentevent.OpenRetry*time.Duration(tries)))
		assert.NoError(t, err)
		return first
	}
	require.True(t, mark(project, 0))
	assert.False(t, mark(project, 0), "the try is not old yet")
	assert.False(t, mark(bson.NewObjectID(), 1), "another project")
	var wg sync.WaitGroup
	var taken atomic.Int32
	for range 8 {
		wg.Go(func() {
			if mark(project, 1) {
				taken.Add(1)
			}
		})
	}
	wg.Wait()
	assert.EqualValues(t, 1, taken.Load())
	require.NoError(t, store.OpenedDone(ctx, "new"))
	assert.False(t, mark(project, 5))
}
