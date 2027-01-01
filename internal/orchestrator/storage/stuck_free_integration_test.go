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

// The heartbeat does not sleep over a defer date, and a project with nothing open but
// what is put off has nothing that stands still.
func TestNextDue_NothingLeftAfterTheGoal(t *testing.T) {
	r := newHand(t)
	later := r.now.Add(3 * time.Hour).Truncate(time.Millisecond)
	r.stuckPut("DEMO-2", taskmodel.StatusSomeday, nil)
	r.stuckPut("DEMO-3", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.DeferUntil = &later })
	r.stuckPut("DEMO-4", taskmodel.StatusDone, nil)
	assert.Empty(t, r.stuckAt(r.now.Add(time.Hour), "DEMO-1"))
	due, err := r.events.NextDue(r.ctx, r.project, r.now)
	assert.NoError(t, err)
	assert.WithinDuration(t, later, due, time.Millisecond)
}

// What was done with a token of an own run is no news to it, also when the token itself
// is deleted: the run keeps the ids.
func TestBetween_OwnDoingAfterTheTokenIsGone(t *testing.T) {
	r := newHand(t)
	id := bson.NewObjectID()
	r.insert("orchestrator_runs", bson.M{"tenantID": r.tenant, "projectID": r.project, "runID": id, "role": model.RoleOrchestrator, "at": r.now})
	r.insert("agent_runs", bson.M{"_id": id, "tenantID": r.tenant, "orchestrator": bson.M{"tokenIDs": bson.A{"first", "second"}}})
	for key, by := range map[string]string{"DEMO-3": "first#abc", "DEMO-4": "second", "DEMO-5": "bob"} {
		r.closedNow(key, func(k *taskmodel.Task) { k.StatusHistory[0].ChangedBy = by })
	}
	got := r.stuckEvents()
	assert.Contains(t, got, string(model.EventClosed)+" DEMO-5")
	assert.NotContains(t, got, string(model.EventClosed)+" DEMO-3")
	assert.NotContains(t, got, string(model.EventClosed)+" DEMO-4")
}
