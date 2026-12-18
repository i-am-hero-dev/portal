//go:build integration

package storage_test

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// Many runs reserving one key at once: exactly one wins; a release by the
// owner lets the key be taken again; another tenant or task is independent;
// no tenant is refused.
func TestSaid_ReserveIsAtomicAndPerTenantAndTask(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_said")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	said := storage.NewSaid(ses)
	require.NoError(t, said.EnsureIndexes(context.Background()))

	ctx := tenant.Set(context.Background(), "u1")
	task := bson.NewObjectID()
	var won atomic.Int32
	var wg sync.WaitGroup
	for range 16 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ok, rerr := said.Reserve(ctx, task, "k")
			assert.NoError(t, rerr)
			if ok {
				won.Add(1)
			}
		}()
	}
	wg.Wait()
	assert.EqualValues(t, 1, won.Load())

	require.NoError(t, said.Release(ctx, task, "k"))
	ok, err := said.Reserve(ctx, task, "k")
	require.NoError(t, err)
	assert.True(t, ok, "released key can be taken again")

	ok, err = said.Reserve(tenant.Set(context.Background(), "u2"), task, "k")
	require.NoError(t, err)
	assert.True(t, ok, "another tenant is independent")
	ok, err = said.Reserve(ctx, bson.NewObjectID(), "k")
	require.NoError(t, err)
	assert.True(t, ok, "another task is independent")

	_, err = said.Reserve(context.Background(), task, "k")
	require.Error(t, err)
	require.Error(t, said.Release(context.Background(), task, "k"))
}
