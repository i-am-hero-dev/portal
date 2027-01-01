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

// stuckEvents reads the events around the start of the test, by kind and key.
func (r *handRig) stuckEvents(sessions ...string) map[string]model.Event {
	r.t.Helper()
	events, err := r.events.Between(r.ctx, &orchestrator.EventQuery{ProjectID: r.project, ProjectKey: "DEMO", Sessions: sessions, Since: r.now.Add(-time.Minute), Until: r.now.Add(time.Minute)})
	require.NoError(r.t, err)
	out := map[string]model.Event{}
	for _, e := range events {
		out[string(e.Kind)+" "+e.TaskKey+e.SessionID] = e
	}
	return out
}

// closedNow is a task that bob closed from review at the start of the test.
func (r *handRig) closedNow(key string, change func(*taskmodel.Task)) *taskmodel.Task {
	return r.stuckPut(key, taskmodel.StatusDone, func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusDone, ChangedBy: "bob", ChangedAt: r.now}}
		if change != nil {
			change(k)
		}
	})
}

// The closing after which an epic has nothing open leaves something to do.
func TestBetween_TheLastClosingOfAnEpic(t *testing.T) {
	for _, field := range []string{"parentTaskID", "dependsOn"} {
		t.Run(field, func(t *testing.T) {
			r := newHand(t)
			epic := r.stuckPut("DEMO-9", taskmodel.StatusInProgress, nil)
			sub := r.closedNow("DEMO-2", nil)
			open := r.stuckPut("DEMO-3", taskmodel.StatusInProgress, nil)
			for _, k := range []*taskmodel.Task{sub, open} {
				if field == "parentTaskID" {
					r.change(k, bson.M{field: epic.ID})
					continue
				}
				_, err := r.ses.Collection("tasks").UpdateByID(r.ctx, epic.ID, bson.M{"$push": bson.M{field: k.ID}})
				require.NoError(t, err)
			}
			// Its own ok, so that only the epic makes a closing count.
			r.says(sub, taskmodel.ReviewOK, r.now.Add(-time.Hour))
			assert.False(t, r.stuckEvents()[string(model.EventClosed)+" DEMO-2"].Leaves, "DEMO-3 is open")

			r.says(open, taskmodel.ReviewOK, r.now.Add(-time.Hour))
			r.change(open, bson.M{"status": taskmodel.StatusDone, "statusHistory": bson.A{taskmodel.StatusChange{From: taskmodel.StatusReview, To: taskmodel.StatusDone, ChangedBy: "bob", ChangedAt: r.now}}})
			assert.True(t, r.stuckEvents()[string(model.EventClosed)+" DEMO-3"].Leaves)
		})
	}
}

// A task closed without a review: its commit holds the release until somebody
// reviews it.
func TestBetween_AClosingWithoutAnOK(t *testing.T) {
	r := newHand(t)
	for _, key := range []string{"DEMO-2", "DEMO-3"} {
		r.reports(r.closedNow(key, nil), "a1b2c3d4", r.now.Add(-30*time.Minute))
	}
	var two taskmodel.Task
	require.NoError(t, r.ses.Collection("tasks").FindOne(r.ctx, bson.M{"tenantID": r.tenant, "key": "DEMO-2"}).Decode(&two))
	r.comment(&two, &taskmodel.Comment{CreatedAt: r.now.Add(-20 * time.Minute), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: "a1b2c3d4"}})
	got := r.stuckEvents()
	assert.False(t, got[string(model.EventClosed)+" DEMO-2"].Leaves, "it has an ok")
	assert.True(t, got[string(model.EventClosed)+" DEMO-3"].Leaves)
}
