//go:build integration

package storage_test

import (
	"context"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

// Every kind of write meets every fault, and is there or not as it says.
func TestMongo_FaultsOfEachWrite(t *testing.T) {
	store := dockermongo.OwnDatabase(t).Collection("notes")
	id := bson.D{{Key: "_id", Value: 1}}
	set := bson.D{{Key: "$set", Value: bson.D{{Key: "done", Value: true}}}}
	for name, w := range map[string]struct {
		starts bool // the document is there before
		do     func(context.Context, *mongo.Collection) error
		done   bson.M // what the write leaves, nil = no document
	}{
		"insert": {do: func(ctx context.Context, c *mongo.Collection) error {
			_, err := c.InsertOne(ctx, bson.M{"_id": 1, "done": true})
			return err
		}, done: bson.M{"_id": int32(1), "done": true}},
		"update": {starts: true, do: func(ctx context.Context, c *mongo.Collection) error {
			_, err := c.UpdateOne(ctx, id, set)
			return err
		}, done: bson.M{"_id": int32(1), "done": true}},
		"replace": {do: func(ctx context.Context, c *mongo.Collection) error {
			_, err := c.ReplaceOne(ctx, id, bson.M{"done": true}, options.Replace().SetUpsert(true))
			return err
		}, done: bson.M{"_id": int32(1), "done": true}},
		"find and update": {starts: true, do: func(ctx context.Context, c *mongo.Collection) error {
			return c.FindOneAndUpdate(ctx, id, set).Err()
		}, done: bson.M{"_id": int32(1), "done": true}},
		"delete": {starts: true, do: func(ctx context.Context, c *mongo.Collection) error {
			_, err := c.DeleteOne(ctx, id)
			return err
		}},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			m := faults.NewMongo(t, dockermongo.SharedURI(t), store.Database().Name())
			c := m.Session().Collection("notes")
			var before []bson.M
			fresh := func() {
				_, err := store.DeleteMany(ctx, bson.D{})
				require.NoError(t, err)
				before = nil
				if w.starts {
					_, err = store.InsertOne(ctx, bson.M{"_id": 1})
					require.NoError(t, err)
					before = []bson.M{{"_id": int32(1)}}
				}
			}
			var after []bson.M
			if w.done != nil {
				after = []bson.M{w.done}
			}
			all := func() (docs []bson.M) {
				cur, err := store.Find(ctx, bson.D{})
				require.NoError(t, err)
				require.NoError(t, cur.All(ctx, &docs))
				return docs
			}

			fresh()
			m.Fail("notes", 1)
			require.ErrorIs(t, w.do(ctx, c), faults.ErrInjected)
			assert.ElementsMatch(t, before, all(), "never sent")
			require.NoError(t, w.do(ctx, c), "once")
			assert.ElementsMatch(t, after, all())

			fresh()
			m.LoseAnswer("notes", 1)
			require.ErrorIs(t, w.do(ctx, c), faults.ErrInjected)
			assert.ElementsMatch(t, after, all(), "MongoDB did it")

			fresh()
			ctx2, step := faults.CancelAfter(t, ctx, 1)
			m.After("notes", 1, step)
			require.NoError(t, w.do(ctx2, c), "the write itself succeeds")
			require.ErrorIs(t, ctx2.Err(), context.Canceled)
			assert.ElementsMatch(t, after, all())
			assert.Zero(t, m.Going(), "a write that failed is forgotten too")
		})
	}
}

func TestMongo_FaultsAreCountedFromOne(t *testing.T) {
	for name, register := range map[string]func(m *faults.Mongo, n int){
		"fail":   func(m *faults.Mongo, n int) { m.Fail("notes", n) },
		"lose":   func(m *faults.Mongo, n int) { m.LoseAnswer("notes", n) },
		"after":  func(m *faults.Mongo, n int) { m.After("notes", n, func() {}) },
		"before": func(m *faults.Mongo, n int) { m.Before("notes", n, func() {}) },
	} {
		for _, n := range []int{-1, 0} {
			assert.Equal(t, 1, fatals(t, func(w *watched) {
				register(faults.NewMongo(w, dockermongo.SharedURI(t), "unused"), n)
			}), "%s %d", name, n)
		}
	}
}

// Only the nth write to the named collection fails; reads and others do not count.
func TestMongo_CountsTheWritesOfOneCollection(t *testing.T) {
	ctx := context.Background()
	m := faults.NewMongo(t, dockermongo.SharedURI(t), dockermongo.OwnDatabase(t).Collection("a").Database().Name())
	a, b := m.Session().Collection("a"), m.Session().Collection("b")
	m.Fail("a", 2)
	insert := func(c *mongo.Collection) error {
		_, err := c.InsertOne(ctx, bson.M{})
		return err
	}
	require.NoError(t, insert(a))
	require.NoError(t, insert(b))
	n, err := a.CountDocuments(ctx, bson.D{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	require.ErrorIs(t, insert(a), faults.ErrInjected)
	require.NoError(t, insert(a))

	// Before runs while MongoDB does not have the write yet, and the write goes on.
	count := func() int64 {
		n, cerr := b.CountDocuments(ctx, bson.D{})
		require.NoError(t, cerr)
		return n
	}
	was, at := count(), int64(-1)
	m.Before("b", 1, func() { at = count() })
	require.NoError(t, insert(b))
	assert.Equal(t, was, at)
	assert.Equal(t, was+1, count())

	// A write that MongoDB refuses is not done.
	done := 0
	m.After("a", 1, func() { done++ })
	_, err = a.InsertOne(ctx, bson.M{"_id": 1})
	require.NoError(t, err)
	assert.Equal(t, 1, done)
	m.After("a", 1, func() { done++ })
	_, err = a.InsertOne(ctx, bson.M{"_id": 1})
	require.True(t, mongo.IsDuplicateKeyError(err))
	assert.Equal(t, 1, done)
	require.NoError(t, insert(a))
	assert.Equal(t, 2, done)
	assert.Zero(t, m.Going(), "nothing is left tracked")

	// Ending one context after a write leaves another one of the same parent alone.
	one, first := faults.CancelAfter(t, ctx, 1)
	two, second := faults.CancelAfter(t, ctx, 1)
	m.After("a", 1, first)
	require.NoError(t, insert(a))
	require.ErrorIs(t, one.Err(), context.Canceled)
	require.NoError(t, two.Err())
	second()
	require.ErrorIs(t, two.Err(), context.Canceled)
}
