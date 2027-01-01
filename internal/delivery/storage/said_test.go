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
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/tenant"
)

// Many runs reserving one key at once: exactly one wins; a release by the
// owner lets the key be taken again; another tenant or task is independent;
// no tenant is refused.
func TestSaid_ReserveIsAtomicAndPerTenantAndTask(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_said")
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

// The table of docs/delivery-states.md, section 5. The keys of another task and of another
// tenant have the same name and stay as they are.
func TestSaid_EveryTransitionInEveryState(t *testing.T) {
	ctx := tenant.Set(context.Background(), "u1")
	reserve := func(s *storage.Said, task bson.ObjectID) (bool, error) { return s.Reserve(ctx, task, "k") }
	giveBack := func(s *storage.Said, task bson.ObjectID) (bool, error) { return false, s.Release(ctx, task, "k") }
	for name, tc := range map[string]struct {
		reserved bool // the state before
		do       func(s *storage.Said, task bson.ObjectID) (bool, error)
		won      bool
		after    bool // reserved afterwards
	}{
		"reserve/free":       {false, reserve, true, true},
		"reserve/reserved":   {true, reserve, false, true},
		"give back/free":     {false, giveBack, false, false},
		"give back/reserved": {true, giveBack, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			ses := dockermongo.OwnDatabase(t)
			said, coll := storage.NewSaid(ses), ses.Collection("task_comment_keys")
			require.NoError(t, said.EnsureIndexes(ctx))
			task := bson.NewObjectID()
			rows := func(filter bson.M) []bson.M {
				cur, err := coll.Find(ctx, filter)
				require.NoError(t, err)
				var all []bson.M
				require.NoError(t, cur.All(ctx, &all))
				return all
			}
			mine := bson.M{"tenantID": "u1", "taskID": task, "key": "k"}
			others := bson.M{"$nor": bson.A{mine}}
			for _, other := range []struct {
				tenant, key string
				task        bson.ObjectID
			}{{"u1", "k", bson.NewObjectID()}, {"u1", "k2", task}, {"u2", "k", task}} {
				ok, err := said.Reserve(tenant.Set(ctx, other.tenant), other.task, other.key)
				require.NoError(t, err)
				require.True(t, ok)
			}
			if tc.reserved {
				ok, err := said.Reserve(ctx, task, "k")
				require.NoError(t, err)
				require.True(t, ok)
			}
			before, around := rows(mine), rows(others)
			require.Len(t, around, 3)

			won, err := tc.do(said, task)
			require.NoError(t, err)
			assert.Equal(t, tc.won, won)
			after := rows(mine)
			if tc.after {
				require.Len(t, after, 1)
			} else {
				assert.Empty(t, after)
			}
			if tc.reserved && tc.after {
				assert.Equal(t, before, after, "the first row stays, with its time")
			}
			assert.ElementsMatch(t, around, rows(others))
		})
	}
}

// The key is stored and the answer lost: the next try gets it. A key of somebody else stays.
func TestSaid_ALostAnswerKeepsNoKey(t *testing.T) {
	const keys = "task_comment_keys"
	ses := dockermongo.OwnDatabase(t)
	require.NoError(t, storage.NewSaid(ses).EnsureIndexes(context.Background()))
	db := faults.NewMongo(t, dockermongo.SharedURI(t), ses.Collection(keys).Database().Name())
	db.LoseAnswer(keys, 1)
	said := storage.NewSaid(db.Session())
	ctx, task := tenant.Set(context.Background(), "u1"), bson.NewObjectID()
	_, err := said.Reserve(ctx, task, "k")
	require.Error(t, err)
	for _, want := range []bool{true, false} {
		mine, rerr := said.Reserve(ctx, task, "k")
		require.NoError(t, rerr)
		assert.Equal(t, want, mine)
	}
}
