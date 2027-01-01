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
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// stuckPut stores a task that was made a day ago.
func (r *handRig) stuckPut(key, status string, change func(*taskmodel.Task)) *taskmodel.Task {
	return r.put(key, status, "", func(k *taskmodel.Task) {
		k.CreatedAt = r.now.Add(-24 * time.Hour)
		if change != nil {
			change(k)
		}
	})
}

// stuckAt returns what stands still at a moment, by task.
func (r *handRig) stuckAt(at time.Time, goal string) map[string]model.Event {
	r.t.Helper()
	events, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", Goal: goal, At: at})
	require.NoError(r.t, err)
	out := map[string]model.Event{}
	for _, e := range events {
		out[e.TaskKey] = e
	}
	return out
}

// Everything the check finds, and what looks like it and is not stuck.
func TestStuck_WhatIsStuck(t *testing.T) {
	r := newHand(t)
	old, long := r.now.Add(-3*time.Hour), r.now.Add(100*time.Hour)
	handed := func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedAt: old}}
	}
	verdict := func(k *taskmodel.Task) { r.says(k, taskmodel.ReviewOK, old) }
	given := func(session string, until time.Time) func(*taskmodel.Task) {
		return func(k *taskmodel.Task) {
			k.Assignment = &taskmodel.Assignment{SessionID: session, AssignedAt: old, ExpiresAt: until}
		}
	}
	asks := []taskmodel.Question{{ID: "q1", Text: "Which one?"}}

	r.stuckPut("DEMO-20", taskmodel.StatusReview, handed)
	r.stuckPut("DEMO-21", taskmodel.StatusReview, func(k *taskmodel.Task) {
		handed(k)
		k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "carol", ExpiresAt: long}
	})
	r.stuckPut("DEMO-22", taskmodel.StatusReview, func(k *taskmodel.Task) { handed(k); k.Questions = asks })
	verdict(r.stuckPut("DEMO-23", taskmodel.StatusReview, handed))
	verdict(r.stuckPut("DEMO-24", taskmodel.StatusReview, func(k *taskmodel.Task) {
		handed(k)
		k.Scenarios = []taskmodel.Scenario{{ID: "S1", Tag: "prod", Text: "It answers"}}
	}))
	byRun := r.stuckPut("DEMO-25", taskmodel.StatusReview, handed)
	r.insert("agent_runs", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": byRun.ID, "state": runnermodel.RunRunning, "review": bson.M{"reaction": bson.NewObjectID()}})

	r.stuckPut("DEMO-30", taskmodel.StatusTodo, given("s1", old.Add(time.Hour)))
	r.stuckPut("DEMO-31", taskmodel.StatusTodo, given("free", long))
	r.stuckPut("DEMO-32", taskmodel.StatusTodo, given("busy", long))
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "free", "endedAt": old})
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "busy", "endedAt": old, "taskID": bson.NewObjectID()})

	open := r.stuckPut("DEMO-40", taskmodel.StatusTodo, nil)
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s2", "taskID": open.ID, "from": old, "to": r.now.Add(55 * time.Minute), "review": true}) // a reviewer did not have it
	r.stuckPut("DEMO-41", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.DependsOn = []bson.ObjectID{open.ID} })
	r.stuckPut("DEMO-42", taskmodel.StatusTodo, func(k *taskmodel.Task) { k.DeferUntil = &long })
	r.stuckPut("DEMO-43", taskmodel.StatusInProgress, func(k *taskmodel.Task) { k.Questions = asks })
	r.stuckPut("DEMO-44", taskmodel.StatusHold, func(k *taskmodel.Task) { k.HeldFrom = taskmodel.StatusTodo })
	r.stuckPut("DEMO-45", taskmodel.StatusSomeday, nil)
	epic := r.stuckPut("DEMO-46", taskmodel.StatusInProgress, nil)
	r.stuckPut("DEMO-47", taskmodel.StatusInProgress, func(k *taskmodel.Task) {
		k.ParentTaskID, k.Claim = &epic.ID, &taskmodel.Claim{ActorID: "bob", ExpiresAt: long}
	})
	left := r.stuckPut("DEMO-48", taskmodel.StatusInProgress, nil)
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s1", "taskID": left.ID, "from": old, "to": r.now.Add(55 * time.Minute)})

	r.stuckPut("DEMO-50", taskmodel.StatusInProgress, func(k *taskmodel.Task) { k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: long} })
	r.insert("agent_stalls", bson.M{"tenantID": r.tenant, "sessionID": "s7", "taskKey": "DEMO-50", "detectedAt": old})
	r.insert("agent_stalls", bson.M{"tenantID": r.tenant, "sessionID": "s8", "taskKey": "DEMO-50", "detectedAt": old, "closedAt": r.now})
	r.stuckPut("DEMO-51", taskmodel.StatusInProgress, nil)
	r.insert("orchestrator_runs", bson.M{"tenantID": r.tenant, "projectID": r.project, "runID": bson.NewObjectID(), "role": "executor", "taskKey": "DEMO-51", "at": old, "endedAt": old})
	r.insert("tasks", &taskmodel.Task{ID: bson.NewObjectID(), TenantID: r.tenant + "-bob", ProjectID: r.project, Key: "DEMO-60", Status: taskmodel.StatusInProgress, CreatedAt: old})

	events, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", At: r.now.Add(62 * time.Minute)})
	require.NoError(t, err)
	got := map[string][]string{}
	for _, e := range events {
		got[e.TaskKey] = append(got[e.TaskKey], string(e.Kind)+" "+e.SessionID)
		if e.TaskKey == "DEMO-24" {
			assert.Equal(t, "Missing is a production check that passes", e.Detail)
		}
		if e.TaskKey == "DEMO-23" {
			assert.Empty(t, e.Detail)
		}
	}
	one := func(kind model.EventKind, session string) []string { return []string{string(kind) + " " + session} }
	nobody := got["DEMO-40"]
	delete(got, "DEMO-40")
	assert.Equal(t, one(model.EventNobody, ""), nobody)
	assert.Equal(t, map[string][]string{
		"DEMO-20": one(model.EventUnreviewed, ""), "DEMO-23": one(model.EventUnclosed, ""), "DEMO-24": one(model.EventUnclosed, ""),
		"DEMO-30": one(model.EventUntaken, "s1"), "DEMO-31": one(model.EventUnclaimed, "free"),
		"DEMO-50": one(model.EventStuck, "s7"), "DEMO-51": {string(model.EventNobody) + " ", string(model.EventRunOver) + " "},
	}, map[string][]string{
		"DEMO-20": got["DEMO-20"], "DEMO-23": got["DEMO-23"], "DEMO-24": got["DEMO-24"], "DEMO-30": got["DEMO-30"],
		"DEMO-31": got["DEMO-31"], "DEMO-50": got["DEMO-50"], "DEMO-51": got["DEMO-51"],
	})
	for _, not := range []string{"DEMO-21", "DEMO-22", "DEMO-25", "DEMO-32", "DEMO-41", "DEMO-42", "DEMO-43", "DEMO-44", "DEMO-45", "DEMO-46", "DEMO-47", "DEMO-48", "DEMO-60"} {
		assert.NotContains(t, got, not)
	}
}
