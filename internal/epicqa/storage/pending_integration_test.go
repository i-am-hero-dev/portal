//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// A task marked again while the drain asks about it keeps its row for the next pass:
// the drain deletes only the mark it read.
func TestPending_ANewMarkDuringTheAsk(t *testing.T) {
	ses := dockermongo.DatabaseWith(t, func(s *mg.Session) error { return storage.NewPending(s).EnsureIndexes(context.Background()) })
	p := storage.NewPending(ses)
	ctx := t.Context()
	task, other := bson.NewObjectID(), bson.NewObjectID()
	require.NoError(t, p.Mark(ctx, "acme", []bson.ObjectID{task, other}, "alice", utc.Now()))

	read, err := p.List(ctx, 10)
	require.NoError(t, err)
	require.Len(t, read, 2)
	require.NoError(t, p.Mark(ctx, "acme", []bson.ObjectID{task}, "bob", utc.Now())) // during the ask
	for _, r := range read {
		require.NoError(t, p.Done(ctx, r))
	}

	left, err := p.List(ctx, 10)
	require.NoError(t, err)
	require.Len(t, left, 1, "the later mark stays")
	assert.Equal(t, task, left[0].TaskID)
	assert.Equal(t, "bob", left[0].Person)

	// GitHub knows nobody: the person of the change stays.
	require.NoError(t, p.Mark(ctx, "acme", []bson.ObjectID{task}, "", utc.Now()))
	left, err = p.List(ctx, 10)
	require.NoError(t, err)
	assert.Equal(t, "bob", left[0].Person)

	// Deleted and marked again: the mark read before the delete is another one.
	require.NoError(t, p.Done(ctx, left[0]))
	require.NoError(t, p.Mark(ctx, "acme", []bson.ObjectID{task}, "carol", utc.Now()))
	require.NoError(t, p.Done(ctx, left[0]))
	again, err := p.List(ctx, 10)
	require.NoError(t, err)
	require.Len(t, again, 1, "an old mark never deletes a new one")
	assert.Equal(t, "carol", again[0].Person)
}
