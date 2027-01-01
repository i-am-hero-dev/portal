//go:build night && integration

package seed_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/seed"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// Between two tests another MongoDB gets the port of the shared server. The second test runs
// its migrations on a new server and writes nothing to the other one.
func TestMigrationsColl_AnotherServerGetsThePort(t *testing.T) {
	defer dockermongo.StopShared() // the package has no TestMain that would
	swap, other := dockermongo.Replaceable(t)
	migrate := func(t *testing.T) {
		coll := dockermongo.OwnDatabase(t).Collection("migrations")
		runner := seed.NewRunner(zap.NewNop(), coll)
		runner.Register(seed.Migration{Version: 1, Description: "first", Up: func(context.Context) error { return nil }})
		require.NoError(t, runner.Run(t.Context()))
		n, err := coll.CountDocuments(t.Context(), bson.D{})
		require.NoError(t, err)
		require.EqualValues(t, 1, n)
	}
	t.Run("before", migrate)
	swap()
	t.Run("after", migrate)

	ses := other.Session("any")
	require.NoError(t, ses.Connect(t.Context()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	names, err := ses.Client().ListDatabaseNames(t.Context(), bson.M{"name": bson.M{"$nin": bson.A{"admin", "config", "local"}}})
	require.NoError(t, err)
	require.Empty(t, names)
}
