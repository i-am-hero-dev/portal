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

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

// expireAsks removes the asks of the session in the tenant of the rig, as their TTL would. The
// database is shared, and other tenants have sessions of the same name.
func (r *handRig) expireAsks(session string, n int) {
	r.t.Helper()
	res, err := r.ses.Collection("orchestrator_asks").DeleteMany(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": session})
	require.NoError(r.t, err)
	require.EqualValues(r.t, n, res.DeletedCount)
}

func TestExpireAsk_LeavesOtherTenants(t *testing.T) {
	mine, theirs := newHand(t), newHand(t)
	for _, r := range []*handRig{mine, theirs} {
		_, err := storage.NewAsks(r.ses).Put(r.ctx, nil, &model.Ask{ProjectID: r.project, SessionID: "one", Slots: 1, At: r.now})
		require.NoError(t, err)
	}
	mine.expireAsks("one", 1)
	n, err := theirs.ses.Collection("orchestrator_asks").CountDocuments(theirs.ctx, bson.M{"tenantID": theirs.tenant, "sessionID": "one"})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
}

func TestPaused_ReadsTheSessionsOnce(t *testing.T) {
	r := newHand(t)
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "one"})
	r.gaveBack("DEMO-1", "one", r.now, true)
	r.gaveBack("DEMO-2", "one", r.now.Add(time.Minute), true)
	_, err := storage.NewAsks(r.ses).Put(r.ctx, nil, &model.Ask{ProjectID: r.project, SessionID: "one", Slots: 1, At: r.now.Add(2 * time.Minute)})
	require.NoError(t, err)
	r.expireAsks("one", 1)
	var reads atomic.Int32
	client, err := mongo.Connect(options.Client().ApplyURI(dockermongo.SharedURI(t)).SetMonitor(&event.CommandMonitor{
		Started: func(_ context.Context, e *event.CommandStartedEvent) {
			if coll, ok := e.Command.Lookup("find").StringValueOK(); ok && coll == "agent_sessions" {
				reads.Add(1)
			}
		},
	}))
	require.NoError(t, err)
	t.Cleanup(func() { assert.NoError(t, client.Disconnect(context.Background())) })
	events := storage.NewEvents(mg.NewSessionFromClient(client, r.ses.Collection("tasks").Database().Name()))
	for call := int32(1); call <= 2; call++ { // the selection, then the check before the write
		got, err := events.Paused(r.ctx, []string{"one"}, r.now.Add(time.Hour))
		require.NoError(t, err)
		assert.Empty(t, got, "the ask still counts")
		assert.Equal(t, call, reads.Load())
	}
}
