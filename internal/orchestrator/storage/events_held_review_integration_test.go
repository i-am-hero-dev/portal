//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// heldHandOver stores a task with a commit that nobody reviewed, handed over at at.
func (r *handRig) heldHandOver(key, status string, at time.Time) *taskmodel.Task {
	k := r.put(key, status, "", func(k *taskmodel.Task) {
		if status == taskmodel.StatusHold {
			k.HeldFrom = taskmodel.StatusReview
		}
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedBy: "bob", ChangedAt: at}}
	})
	r.insert("task_comments", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": k.ID, "type": "report", "createdAt": at, "report": bson.M{"commits": bson.A{bson.M{"sha": "a1b2c3d4"}}}})
	return k
}

func TestWake_AHoldEndedInReview(t *testing.T) {
	r := newHand(t)
	k := r.heldHandOver("DEMO-2", taskmodel.StatusHold, r.now.Add(-12*time.Hour))
	assert.Empty(t, r.between(r.now.Add(-time.Minute), r.now.Add(time.Minute)), "on hold")
	r.change(k, bson.M{"status": taskmodel.StatusReview, "heldFrom": "", "heldLog": bson.A{taskmodel.HeldChange{At: r.now, Lifted: true}}})
	events := r.pullsAll(r.now.Add(-time.Minute), r.now.Add(time.Minute))
	require.Len(t, events, 1)
	assert.Equal(t, model.EventUnreviewed, events[0].Kind)
	assert.Equal(t, "DEMO-2", events[0].TaskKey)
	assert.WithinDuration(t, r.now, events[0].At, time.Millisecond, "news since the hold ended")
}

// The heartbeat's check dates a hand-over that waits for a reviewer by the hand-over:
// by that the service knows which one was overlooked.
func TestWake_ARunIsToldOfAnOverlookedReview(t *testing.T) {
	r := newHand(t)
	long := r.now.Add(-12 * time.Hour)
	r.heldHandOver("DEMO-2", taskmodel.StatusReview, long)
	r.put("DEMO-3", taskmodel.StatusReview, "", func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedBy: "bob", ChangedAt: r.now}}
	})
	found, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", Goal: "DEMO-1", At: r.now.Add(time.Minute)})
	require.NoError(t, err)
	at := map[string]time.Time{}
	for _, e := range found {
		if e.Kind == model.EventUnreviewed {
			at[e.TaskKey] = e.At
		}
	}
	require.Len(t, at, 2)
	assert.WithinDuration(t, long, at["DEMO-2"], time.Millisecond)
	assert.WithinDuration(t, r.now, at["DEMO-3"], time.Millisecond)
}
