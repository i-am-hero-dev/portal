//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/utc"
)

// between returns the events of the minutes around now, as "kind key".
func (r *handRig) between(since, until time.Time) []string {
	r.t.Helper()
	events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Since: since, Until: until})
	require.NoError(r.t, err)
	out := []string{}
	for _, e := range events {
		out = append(out, string(e.Kind)+" "+e.TaskKey)
	}
	return out
}

// A task whose waiting claim iamhero released can be started: that is an event, and
// the session that is still bound to it does not hide it. A blocked one is neither.
func TestBetween_AReleasedWaitingClaim(t *testing.T) {
	r := newHand(t)
	blocker := r.put("DEMO-40", taskmodel.StatusSomeday, "", nil)
	parked := func(key string, change func(*taskmodel.Task)) *taskmodel.Task {
		return r.put(key, taskmodel.StatusInProgress, taskmodel.PriorityHigh, func(k *taskmodel.Task) {
			k.Claim = &taskmodel.Claim{ActorID: caller, ActorType: "agent", ClaimedAt: r.now.Add(-time.Hour), ExpiresAt: r.now.Add(time.Hour),
				Waits: &taskmodel.ClaimWait{For: "CI run 12", At: r.now.Add(-20 * time.Minute)}}
			if change != nil {
				change(k)
			}
		})
	}
	k := parked("DEMO-21", nil)
	blocked := parked("DEMO-41", func(k *taskmodel.Task) { k.DependsOn = []bson.ObjectID{blocker.ID} })
	r.open("s1", bson.M{"taskID": k.ID, "mcpCallers": bson.A{caller}})
	tasks := taskstore.NewMongoStorage(r.ses, zap.NewNop())
	for _, one := range []*taskmodel.Task{k, blocked} {
		seen, err := tasks.FindByID(r.ctx, one.ID)
		require.NoError(t, err)
		require.NoError(t, tasks.ReleaseWait(r.ctx, seen, taskmodel.NewWaitRelease(seen.Claim, "s1"),
			&taskmodel.StatusChange{From: seen.Status, To: taskmodel.StatusTodo, ChangedBy: "system", ActorType: "system"}, &taskmodel.ClaimEvent{Action: taskmodel.ClaimActionReleased}))
	}
	at := utc.Now().Add(time.Minute)
	events := r.between(r.now.Add(-time.Minute), at)
	assert.Contains(t, events, string(model.EventReady)+" DEMO-21")
	assert.NotContains(t, events, string(model.EventReady)+" DEMO-41")
	nobody, err := r.events.Nobody(r.ctx, r.project, at)
	require.NoError(t, err)
	var keys []string
	for _, u := range nobody {
		keys = append(keys, u.TaskKey)
	}
	assert.Contains(t, keys, "DEMO-21", "the old binding does not hide it")
	assert.NotContains(t, keys, "DEMO-41")
}

// A reading that found no reader is an event once a reader is there. One that somebody
// ended by hand is none; one that ran out without an end is.
func TestBetween_Readings(t *testing.T) {
	r := newHand(t)
	read := func(key string, reading *taskmodel.Reading) {
		reading.ID, reading.StartedAt, reading.ExpiresAt = bson.NewObjectID(), r.now, r.now
		r.put(key, taskmodel.StatusTodo, "", func(k *taskmodel.Task) { k.Reading = reading })
	}
	came := r.now.Add(time.Second)
	read("DEMO-6", &taskmodel.Reading{Hash: "h", Ended: "no computer of yours is on", NoReader: true})
	read("DEMO-7", &taskmodel.Reading{Hash: "h", Ended: "no computer of yours is on", NoReader: true, ReadableAt: &came})
	read("DEMO-8", &taskmodel.Reading{Hash: "h"})
	read("DEMO-9", &taskmodel.Reading{Hash: "h", Ended: "somebody ended it"})
	events := r.between(r.now.Add(-time.Second), r.now.Add(time.Minute))
	assert.Contains(t, events, string(model.EventReadable)+" DEMO-7")
	assert.Contains(t, events, string(model.EventUnread)+" DEMO-8")
	for _, none := range []string{"DEMO-6", "DEMO-9"} {
		assert.NotContains(t, events, string(model.EventReadable)+" "+none)
		assert.NotContains(t, events, string(model.EventUnread)+" "+none)
	}
}
