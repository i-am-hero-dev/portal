//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"iamhero.dev/internal/seed"
	"iamhero.dev/internal/seed/migrations"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// The description is logged and stored on every database, so it names no task.
func TestContextCleanup_RecordedOnceWithoutATaskKey(t *testing.T) {
	const want = "contexts: one-off cleanup of the hosted instance (no-op elsewhere)"
	coll := dockermongo.OwnDatabase(t).Collection("migrations")
	core, logs := observer.New(zap.InfoLevel)
	runner := seed.NewRunner(zap.New(core), coll)
	runner.Register(migrations.ContextCleanup(nil))

	require.NoError(t, runner.Run(context.Background()))
	require.NoError(t, runner.Run(context.Background()))

	started := logs.FilterMessage("running migration").All()
	require.Len(t, started, 1)
	assert.Equal(t, want, started[0].ContextMap()["description"])

	var rows []bson.M
	cursor, err := coll.Find(t.Context(), bson.D{})
	require.NoError(t, err)
	require.NoError(t, cursor.All(t.Context(), &rows))
	require.Len(t, rows, 1)
	assert.EqualValues(t, 30, rows[0]["version"])
	assert.Equal(t, want, rows[0]["description"])
	assert.Equal(t, "success", rows[0]["status"])
}
