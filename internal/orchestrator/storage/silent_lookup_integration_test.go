//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
	taskstorage "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

// However many sessions are asked about, their silent ends are one read, by an index.
func TestSilent_ManySessionsAreOneIndexedRead(t *testing.T) {
	r := newHand(t)
	r.ses = dockermongo.OwnDatabase(t) // the profiler and the task indexes are of the database
	require.NoError(t, handSchema(r.ses))
	require.NoError(t, taskstorage.NewMongoStorage(r.ses, zap.NewNop()).EnsureIndexes(r.ctx))
	r.events = storage.NewEvents(r.ses)
	ids := []string{"one", "two", "three", "four"}
	for _, id := range ids {
		r.open(id, bson.M{"lastEventAt": r.ago(time.Hour)})
	}
	for range 50 {
		key := "DEMO-" + bson.NewObjectID().Hex()
		r.put(key, taskmodel.StatusDone, "", func(k *taskmodel.Task) {
			k.Number = int64(k.ID.Timestamp().Unix())
			k.ProjectID = bson.NewObjectID()
			k.Refusals = []taskmodel.Refusal{{SessionID: "one", At: r.ago(time.Minute), Silent: true}}
		})
	}
	db := r.ses.Collection("tasks").Database()
	require.NoError(t, db.RunCommand(r.ctx, bson.D{{Key: "profile", Value: 2}}).Err())

	got, err := r.events.Silent(r.ctx, ids, r.now)
	require.NoError(t, err)
	assert.Len(t, got, 1)

	require.NoError(t, db.RunCommand(r.ctx, bson.D{{Key: "profile", Value: 0}}).Err())
	cur, err := db.Collection("system.profile").Find(r.ctx, bson.M{"op": "query"})
	require.NoError(t, err)
	var ops []struct {
		NS   string `bson:"ns"`
		Plan string `bson:"planSummary"`
	}
	require.NoError(t, cur.All(r.ctx, &ops))
	require.Len(t, ops, 2, "the sessions, then the tasks")
	assert.Contains(t, ops[1].NS, ".tasks")
	assert.Contains(t, ops[1].Plan, "refusals.sessionID")
}
