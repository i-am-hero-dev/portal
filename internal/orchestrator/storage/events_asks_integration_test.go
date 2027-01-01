//go:build integration

package storage_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
)

// asksOf is the store of the requests, with s1 and s2 at work. r.now is cut to what Mongo keeps.
func asksOf(t *testing.T) (*handRig, *storage.Asks) {
	r := newHand(t)
	r.now = r.now.Truncate(time.Millisecond)
	asks := storage.NewAsks(r.ses)
	require.NoError(t, asks.EnsureIndexes(r.ctx))
	for _, id := range []string{"s1", "s2"} {
		r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": id, "taskID": bson.NewObjectID(), "lastEventAt": r.now, "createdAt": r.now.Add(-time.Hour)})
	}
	return r, asks
}

func (r *handRig) asksPut(asks *storage.Asks, old *model.Ask, project bson.ObjectID, session string, slots int, at time.Time) *model.Ask {
	r.t.Helper()
	a, err := asks.Put(r.ctx, old, &model.Ask{ProjectID: project, SessionID: session, Slots: slots, At: at})
	require.NoError(r.t, err)
	return a
}

// asksHand assigns a new task to the session at a moment.
func (r *handRig) asksHand(key, session string, at time.Time) {
	r.put(key, taskmodel.StatusTodo, "", func(k *taskmodel.Task) {
		k.CreatedAt = at.Add(-48 * time.Hour)
		k.Assignment = &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: session, AssignedAt: at, ExpiresAt: at.Add(5 * time.Hour)}
	})
}

// asksEvents are the requests for work that Between returns, by session with the slots left.
func (r *handRig) asksEvents(project bson.ObjectID, sessions ...string) map[string]int {
	r.t.Helper()
	events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: project, ProjectKey: "DEMO", Sessions: sessions, Since: r.now.Add(-time.Minute), Until: r.now.Add(time.Minute)})
	require.NoError(r.t, err)
	out := map[string]int{}
	for _, e := range events {
		if e.Kind == model.EventAsks {
			out[e.SessionID] = e.Slots
		}
	}
	return out
}

// What the session got since it asked is taken off, and nobody is told of a session that
// is closed or off the list.
func TestWake_ASessionAsksForWorkAndGetsSome(t *testing.T) {
	r, asks := asksOf(t)
	one := r.asksPut(asks, nil, r.project, "s1", 1, r.now)
	two := r.asksPut(asks, nil, r.project, "s2", 3, r.now)
	assert.Equal(t, map[string]int{"s1": 1, "s2": 3}, r.asksEvents(r.project, "s1", "s2"))

	r.asksHand("DEMO-21", "s1", r.now.Add(time.Second))
	r.asksHand("DEMO-22", "s2", r.now.Add(time.Second))
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s2", "taskID": bson.NewObjectID(), "from": r.now.Add(time.Second)})
	assert.Equal(t, map[string]int{"s2": 1}, r.asksEvents(r.project, "s1", "s2"))
	for a, want := range map[*model.Ask]int{one: 1, two: 2} {
		got, err := asks.Got(r.ctx, a, r.now.Add(time.Minute))
		require.NoError(t, err)
		assert.Equal(t, want, got, a.SessionID)
	}

	r.asksPut(asks, one, r.project, "s1", 5, r.now.Add(2*time.Second))
	r.asksPut(asks, two, r.project, "s2", 5, r.now.Add(2*time.Second))
	_, err := r.ses.Collection("agent_sessions").UpdateOne(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "s1"}, bson.M{"$set": bson.M{"closed": true}})
	require.NoError(t, err)
	assert.Empty(t, r.asksEvents(r.project, "s1"))
}

// Of two requests at the same moment one is stored, and both callers get that one.
func TestAsk_TwoAtOnce(t *testing.T) {
	r, asks := asksOf(t)
	var old *model.Ask
	for round := range 5 {
		at := r.now.Add(time.Duration(round) * time.Hour)
		var wg sync.WaitGroup
		got := make([]*model.Ask, 8)
		for i := range got {
			wg.Go(func() {
				a, err := asks.Put(r.ctx, old, &model.Ask{ProjectID: r.project, SessionID: "s1", Slots: i%5 + 1, At: at.Add(time.Duration(i) * time.Millisecond)})
				assert.NoError(t, err)
				got[i] = a
			})
		}
		wg.Wait()
		old = got[0]
		n, err := r.ses.Collection("orchestrator_asks").CountDocuments(r.ctx, bson.M{"tenantID": r.tenant})
		require.NoError(t, err)
		assert.EqualValues(t, 1, n)
		for _, a := range got {
			require.NotNil(t, a)
			assert.True(t, a.At.Equal(got[0].At))
			assert.Equal(t, got[0].Slots, a.Slots)
		}
	}
}

// A request that replaces one moves to its project: only that one reads it.
func TestAsk_OneProjectAtATime(t *testing.T) {
	r, asks := asksOf(t)
	other := bson.NewObjectID()
	old := r.asksPut(asks, nil, r.project, "s1", 1, r.now)
	r.asksPut(asks, old, other, "s1", 1, r.now.Add(time.Second))
	last, err := asks.Last(r.ctx, "s1")
	require.NoError(t, err)
	assert.Equal(t, other, last.ProjectID)
	n, err := r.ses.Collection("orchestrator_asks").CountDocuments(r.ctx, bson.M{"tenantID": r.tenant})
	require.NoError(t, err)
	assert.EqualValues(t, 1, n)
	assert.Empty(t, r.asksEvents(r.project, "s1"), "the other project has it now")
	assert.Equal(t, map[string]int{"s1": 1}, r.asksEvents(other, "s1"))
}
