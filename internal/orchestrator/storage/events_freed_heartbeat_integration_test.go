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
	"iamhero.dev/internal/orchestrator/storage"
	taskmodel "iamhero.dev/internal/task/model"
)

// handedOver stores a task with a commit that nobody reviewed, half a day after its hand-over.
func (r *freedRig) handedOver(key, status string) {
	at := r.at().Add(-12 * time.Hour)
	k := r.put(key, status, "", func(k *taskmodel.Task) {
		if status == taskmodel.StatusHold {
			k.HeldFrom = taskmodel.StatusReview
		}
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedBy: "bob", ChangedAt: at}}
	})
	r.comment(k, &taskmodel.Comment{CreatedAt: at, Type: "report", Report: &taskmodel.Report{Commits: []taskmodel.CommitRef{{SHA: "a1b2c3d4"}}}})
}

// stuck names what stands still, as "kind key".
func (r *freedRig) stuck(q *orchestrator.StuckQuery) []string {
	r.t.Helper()
	q.ProjectID, q.ProjectKey, q.At = r.project, "DEMO", r.at()
	events, err := r.handRig.events.Stuck(r.ctx, q)
	require.NoError(r.t, err)
	var out []string
	for _, e := range events {
		out = append(out, string(e.Kind)+" "+e.TaskKey)
	}
	return out
}

func TestWake_ATaskOnHoldIsNotInReview(t *testing.T) {
	r := newFreed(t)
	r.handedOver("DEMO-20", taskmodel.StatusHold)
	assert.Empty(t, r.stuck(&orchestrator.StuckQuery{}))
	r.handedOver("DEMO-21", taskmodel.StatusReview)
	assert.Equal(t, []string{string(model.EventUnreviewed) + " DEMO-21"}, r.stuck(&orchestrator.StuckQuery{}))
}

func TestWake_ACommitOfAHeldTaskHoldsMain(t *testing.T) {
	r := newFreed(t)
	r.handedOver("DEMO-2", taskmodel.StatusHold)
	holds := &model.Event{Kind: model.EventHoldsMain, TaskKey: "DEMO-2", At: r.at().Add(-time.Hour), SHA: "a1b2c3d4"}
	assert.Equal(t, []string{string(model.EventHoldsMain) + " DEMO-2"}, r.stuck(&orchestrator.StuckQuery{Holds: holds, HoldsTasks: []string{"DEMO-2"}}))
}

// Told returns the runs that finished their turn, with what woke them and what they passed over.
func TestWake_WhatARunPassedOverIsToldOnceMore(t *testing.T) {
	r := newFreed(t)
	add := func(state string) bson.ObjectID {
		id := bson.NewObjectID()
		require.NoError(t, storage.New(r.ses).AddRun(r.ctx, &model.Run{ProjectID: r.project, RunID: id, Role: model.RoleOrchestrator, At: r.at(), Through: r.at(),
			Log: &model.Log{Woke: []model.Reason{{Kind: model.EventUnreviewed, TaskKey: "DEMO-21"}}, Missed: []string{"DEMO-21"}}}))
		r.insert("agent_runs", bson.M{"_id": id, "tenantID": r.tenant, "state": state, "exitCode": map[string]any{"cleaned": 0}[state]})
		return id
	}
	done := add("cleaned")
	add("failed")
	told, err := r.handRig.events.Told(r.ctx, r.project, r.at().Add(-time.Hour))
	require.NoError(t, err)
	require.Len(t, told, 1)
	assert.Equal(t, done, told[0].RunID)
	assert.False(t, told[0].Through.IsZero())
	assert.Equal(t, []string{"DEMO-21"}, told[0].Log.Missed)
	assert.Equal(t, []model.Reason{{Kind: model.EventUnreviewed, TaskKey: "DEMO-21"}}, told[0].Log.Woke)
	later, err := r.handRig.events.Told(r.ctx, r.project, r.at().Add(time.Hour))
	require.NoError(t, err)
	assert.Empty(t, later)
}
