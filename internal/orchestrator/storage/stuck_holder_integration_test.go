//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// Of a goal that is open only what it needs counts; the rest of the project
// does once it is closed.
func TestStuck_NobodyOnTheGoal(t *testing.T) {
	r := newHand(t)
	goal := r.stuckPut("DEMO-1", taskmodel.StatusInProgress, nil)
	needed := r.stuckPut("DEMO-3", taskmodel.StatusTodo, nil)
	r.stuckPut("DEMO-2", taskmodel.StatusTodo, func(k *taskmodel.Task) {
		k.ParentTaskID, k.DependsOn = &goal.ID, []bson.ObjectID{needed.ID}
	})
	r.stuckPut("DEMO-9", taskmodel.StatusTodo, nil)
	at := r.now.Add(time.Hour)
	got := r.stuckAt(at, "DEMO-1")
	assert.Equal(t, model.EventNobody, got["DEMO-3"].Kind)
	assert.Len(t, got, 1)
	r.change(goal, bson.M{"status": taskmodel.StatusDone})
	assert.Equal(t, model.EventNobody, r.stuckAt(at, "DEMO-1")["DEMO-9"].Kind)
}

// A task that somebody began and nobody has is named also when the open goal does not
// need it. The other tasks of the project stay out of it.
func TestStuck_ATaskInProgressWithoutAHolder(t *testing.T) {
	r := newHand(t)
	at := r.now.Add(time.Hour)
	claimed := func(until time.Duration) func(*taskmodel.Task) {
		return func(k *taskmodel.Task) { k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: at.Add(until)} }
	}
	r.stuckPut("DEMO-1", taskmodel.StatusInProgress, claimed(100*time.Hour))
	left := r.stuckPut("DEMO-20", taskmodel.StatusInProgress, nil)
	for session, ago := range map[string]time.Duration{"earlier": 3 * time.Hour, "author": time.Hour} {
		r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": session, "taskID": left.ID, "from": left.CreatedAt, "to": at.Add(-ago)})
	}
	r.stuckPut("DEMO-21", taskmodel.StatusInProgress, claimed(-29*time.Minute))
	r.stuckPut("DEMO-22", taskmodel.StatusHold, func(k *taskmodel.Task) { k.HeldFrom = taskmodel.StatusInProgress })
	r.stuckPut("DEMO-23", taskmodel.StatusInProgress, claimed(time.Hour))
	r.stuckPut("DEMO-24", taskmodel.StatusInProgress, func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{SessionID: "busy", AssignedAt: at.Add(-time.Minute), ExpiresAt: at.Add(time.Hour)}
	})
	r.stuckPut("DEMO-25", taskmodel.StatusTodo, nil)
	r.stuckPut("DEMO-26", taskmodel.StatusInProgress, claimed(-31*time.Minute))
	released := func(ago time.Duration) func(*taskmodel.Task) {
		return func(k *taskmodel.Task) { changed := at.Add(-ago); k.LastStatusChangeAt = &changed }
	}
	r.stuckPut("DEMO-27", taskmodel.StatusInProgress, released(time.Minute)) // it was on hold until then
	r.stuckPut("DEMO-28", taskmodel.StatusInProgress, released(31*time.Minute))

	got := r.stuckAt(at, "DEMO-1")
	assert.Equal(t, "author", got["DEMO-20"].SessionID)
	for _, key := range []string{"DEMO-20", "DEMO-26", "DEMO-28"} {
		assert.Equal(t, model.EventNobody, got[key].Kind, key)
	}
	for _, not := range []string{"DEMO-21", "DEMO-22", "DEMO-23", "DEMO-24", "DEMO-25", "DEMO-27"} {
		assert.NotContains(t, got, not)
	}
}

// It was handed to a free session a day ago and on hold until now: the time to take it
// starts with the end of the hold.
func TestStuck_AnAssignmentFromBeforeTheHold(t *testing.T) {
	r := newHand(t)
	at := r.now.Add(time.Hour)
	day := r.now.Add(-24 * time.Hour)
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "free", "endedAt": day})
	for key, ago := range map[string]time.Duration{"DEMO-30": time.Minute, "DEMO-31": time.Hour} {
		r.stuckPut(key, taskmodel.StatusTodo, func(k *taskmodel.Task) {
			ended := at.Add(-ago)
			k.LastStatusChangeAt = &ended
			k.Assignment = &taskmodel.Assignment{SessionID: "free", AssignedAt: day, ExpiresAt: at.Add(time.Hour)}
		})
	}
	got := r.stuckAt(at, "DEMO-1")
	assert.Equal(t, model.EventUnclaimed, got["DEMO-31"].Kind)
	assert.Equal(t, "free", got["DEMO-31"].SessionID)
	assert.NotContains(t, got, "DEMO-30")
}
