//go:build integration

package storage_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/mg"
)

// faulty is a connection to the database of s whose writes can be failed or followed.
func faulty(t *testing.T, s *bench) *faults.Mongo {
	t.Helper()
	return faults.NewMongo(t, dockermongo.SharedURI(t), s.coll().Database().Name())
}

// before is a connection to the database of s that runs f once, just before the
// first command of that name on the collection is sent.
func before(t *testing.T, s *bench, command, collection string, f func()) *mg.Session {
	t.Helper()
	var once sync.Once
	ran := false
	monitor := &event.CommandMonitor{Started: func(_ context.Context, e *event.CommandStartedEvent) {
		if name, ok := e.Command.Lookup(command).StringValueOK(); ok && name == collection {
			once.Do(func() { ran = true; f() })
		}
	}}
	client, err := mongo.Connect(options.Client().ApplyURI(dockermongo.SharedURI(t)).SetMonitor(monitor))
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.True(t, ran, "no %s on %s: the test shows nothing", command, collection)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		assert.NoError(t, client.Disconnect(ctx))
	})
	return mg.NewSessionFromClient(client, s.coll().Database().Name())
}
