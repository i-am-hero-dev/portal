//go:build integration

package storage_test

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/event"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"

	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// The version before kept a request per project: a session of two projects had two.
func TestAsksEnsureIndexes_OverRequestsOfTwoProjects(t *testing.T) {
	ses := dockermongo.PackageDatabase(t)
	asks := ses.Collection("orchestrator_asks")
	const oldIndex = "tenantID_1_projectID_1_sessionID_1"
	require.NoError(t, asks.Drop(t.Context())) // with the indexes of an earlier test
	_, err := asks.Indexes().CreateOne(t.Context(), mongo.IndexModel{
		Keys: bson.D{{Key: "tenantID", Value: 1}, {Key: "projectID", Value: 1}, {Key: "sessionID", Value: 1}}, Options: options.Index().SetUnique(true),
	})
	require.NoError(t, err)
	now := utc.Now().Truncate(time.Millisecond)
	put := func(tenant, session string, at time.Time) bson.ObjectID {
		id := bson.NewObjectID()
		_, ierr := asks.InsertOne(t.Context(), bson.M{"_id": id, "tenantID": tenant, "projectID": bson.NewObjectID(), "sessionID": session, "slots": 1, "at": at})
		require.NoError(t, ierr)
		return id
	}
	newest := put("alice", "s1", now)
	put("alice", "s1", now.Add(-time.Hour))
	put("alice", "s2", now) // the same moment: the later id stays
	second := put("alice", "s2", now)
	single := put("alice", "s3", now.Add(-time.Hour))
	other := put("bob", "s1", now.Add(-2*time.Hour))

	for range 2 { // and the next start changes nothing
		require.NoError(t, storage.NewAsks(ses).EnsureIndexes(t.Context()))
		cur, ferr := asks.Find(t.Context(), bson.M{})
		require.NoError(t, ferr)
		var rows []struct {
			ID bson.ObjectID `bson:"_id"`
		}
		require.NoError(t, cur.All(t.Context(), &rows))
		ids := make([]bson.ObjectID, len(rows))
		for i := range rows {
			ids[i] = rows[i].ID
		}
		assert.ElementsMatch(t, []bson.ObjectID{newest, second, single, other}, ids)
	}
	_, err = asks.InsertOne(t.Context(), bson.M{"tenantID": "alice", "projectID": bson.NewObjectID(), "sessionID": "s1", "at": now})
	assert.True(t, mongo.IsDuplicateKeyError(err), "one per session now")
	specs, err := asks.Indexes().ListSpecifications(t.Context())
	require.NoError(t, err)
	for i := range specs {
		assert.NotEqual(t, oldIndex, specs[i].Name)
	}
}

// A hub of the version before still runs while the new one starts: it writes the second
// request of a session again, right after that was cleaned away.
func TestAsksEnsureIndexes_WhileAnOlderHubWrites(t *testing.T) {
	ses := dockermongo.PackageDatabase(t)
	asks := ses.Collection("orchestrator_asks")
	require.NoError(t, asks.Drop(t.Context()))
	now := utc.Now().Truncate(time.Millisecond)
	put := func() error {
		_, err := asks.InsertOne(t.Context(), bson.M{"tenantID": "alice", "projectID": bson.NewObjectID(), "sessionID": "s1", "slots": 1, "at": now})
		return err
	}
	require.NoError(t, put())
	require.NoError(t, put())
	var cleaned atomic.Int32
	var late atomic.Value
	client, err := mongo.Connect(options.Client().ApplyURI(dockermongo.SharedURI(t)).SetMonitor(&event.CommandMonitor{
		Succeeded: func(_ context.Context, e *event.CommandSucceededEvent) {
			if e.CommandName == "delete" && cleaned.Add(1) == 1 {
				if perr := put(); perr != nil {
					late.Store(perr)
				}
			}
		},
	}))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, client.Disconnect(context.Background())) })
	require.NoError(t, storage.NewAsks(mg.NewSessionFromClient(client, asks.Database().Name())).EnsureIndexes(t.Context()))
	assert.Nil(t, late.Load())
	assert.EqualValues(t, 2, cleaned.Load())
	n, err := asks.CountDocuments(t.Context(), bson.M{})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
}
