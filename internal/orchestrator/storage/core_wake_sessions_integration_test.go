//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	eventstore "iamhero.dev/internal/agentevent/storage"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/storage"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A session is free once, however long somebody talks to it after that.
func TestWake_ASessionIsFreeOnce(t *testing.T) {
	r := newHand(t)
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "s1"})
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s1", "from": r.now.Add(-time.Hour), "to": r.now})
	turn := func(at time.Time) []string {
		r.insert("agent_events", bson.M{"tenantID": r.tenant, "sessionID": "s1", "hookEvent": "Stop", "receivedAt": at})
		_, err := r.ses.Collection("agent_sessions").UpdateMany(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "s1"}, bson.M{"$set": bson.M{"endedAt": at}})
		require.NoError(t, err)
		return r.coreSee(coreQuery{since: at.Add(-time.Second), until: at.Add(time.Second), sessions: []string{"s1"}})
	}
	assert.Contains(t, turn(r.now), "idle s1")
	r.coreTold(r.now.Add(time.Second), true, model.Reason{Kind: model.EventIdle, Who: "s1"})
	for i := range 3 {
		assert.NotContains(t, turn(r.now.Add(time.Duration(i+1)*time.Minute)), "idle s1")
	}
}

// The time of a review is kept for the spend. It is no task that was given back.
func TestWake_AReviewMakesNoSessionFree(t *testing.T) {
	r := newHand(t)
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "s1", "endedAt": r.now})
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "s1", "from": r.now.Add(-time.Hour), "to": r.now, "review": true})
	got := r.coreSee(coreQuery{since: r.now.Add(-time.Minute), until: r.now.Add(time.Minute), sessions: []string{"s1"}})
	assert.NotContains(t, got, "idle s1")
}

func TestWake_ABlockerOfAnotherProject(t *testing.T) {
	r := newHand(t)
	blocker := r.put("OTHER-1", taskmodel.StatusDone, "", func(k *taskmodel.Task) {
		k.ProjectID = bson.NewObjectID()
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusDone, ChangedBy: "bob", ChangedAt: r.now}}
	})
	r.put("DEMO-2", taskmodel.StatusTodo, "", func(k *taskmodel.Task) { k.DependsOn = []bson.ObjectID{blocker.ID} })
	got := r.coreSee(coreQuery{since: r.now.Add(-time.Minute), until: r.now.Add(time.Minute)})
	assert.Equal(t, []string{"ready DEMO-2"}, got)
}

func TestWake_ACommandOnAClosedTask(t *testing.T) {
	r := newHand(t)
	old := r.put("DEMO-2", taskmodel.StatusDone, "", func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusReview, To: taskmodel.StatusDone, ChangedBy: "bob", ChangedAt: r.now.Add(-24 * time.Hour)}}
	})
	r.comment(old, &taskmodel.Comment{CreatedAt: r.now, Type: taskmodel.CommentCommand})
	events := r.coreEvents(coreQuery{since: r.now.Add(-time.Minute), until: r.now.Add(time.Minute)})
	require.Len(t, events, 1)
	assert.Equal(t, model.EventCommand, events[0].Kind)
	assert.Equal(t, taskmodel.StatusDone, events[0].Status)
}

// The computer slept: the episode of a silent session was closed as "gone" meanwhile. It
// is an event again when it is opened again, unless a run that finished was told of it.
func TestWake_ASilentSessionIsToldAfterItsComputerSlept(t *testing.T) {
	r := newHand(t)
	stalls := eventstore.NewStallStorage(r.ses)
	require.NoError(t, stalls.EnsureIndexes(r.ctx))
	task := r.put("DEMO-2", taskmodel.StatusInProgress, "", nil)
	silent := r.now.Add(-20 * time.Minute)
	open := func(at time.Time) {
		created, err := stalls.OpenStall(r.ctx, &eventmodel.Stall{TenantID: r.tenant, SessionID: "s7", TaskID: task.ID, TaskKey: task.Key, LastEventAt: silent, DetectedAt: at})
		require.NoError(t, err)
		require.True(t, created)
	}
	gone := func(at time.Time) {
		rows, err := stalls.OpenStallsOf(r.ctx, r.tenant)
		require.NoError(t, err)
		require.Len(t, rows, 1)
		require.NoError(t, stalls.CloseStall(r.ctx, rows[0].ID, at, eventmodel.StallMachineGone))
	}
	seen := func(at time.Time) []string {
		return r.coreSee(coreQuery{since: at.Add(-time.Second), until: at.Add(time.Minute)})
	}
	open(r.now)
	assert.Equal(t, []string{"stuck DEMO-2 s7"}, seen(r.now))
	gone(r.now)
	back := r.now.Add(time.Hour)
	open(back)
	r.coreTold(r.now.Add(time.Second), false, model.Reason{Kind: model.EventStuck, TaskKey: "DEMO-2", Who: "s7"})
	assert.Equal(t, []string{"stuck DEMO-2 s7"}, seen(back), "the run that was told did not finish")
	r.coreTold(back.Add(time.Second), true, model.Reason{Kind: model.EventStuck, TaskKey: "DEMO-2", Who: "s7"})
	gone(back)
	later := back.Add(time.Hour)
	open(later)
	assert.Empty(t, seen(later), "a run that finished knows of this silence")
}

// What a run was told of counts when it finished its turn, or a person stopped it; not
// when it failed or was stopped for its time.
func TestHandled_HowTheRunEnded(t *testing.T) {
	r := newHand(t)
	store := storage.New(r.ses)
	var ids, want []bson.ObjectID
	for _, c := range []struct {
		host    bson.M
		handled bool
	}{
		{bson.M{"state": runnermodel.RunCleaned, "exitCode": 0}, true},
		{bson.M{"state": runnermodel.RunCleaned, "exitCode": -1, "cancelRequested": true, "orchestrator": bson.M{"timedOut": false}}, true},
		{bson.M{"state": runnermodel.RunCancelled}, true},
		{bson.M{"state": runnermodel.RunFailed, "exitCode": -1, "cancelRequested": true, "orchestrator": bson.M{"timedOut": true}}, false},
		{bson.M{"state": runnermodel.RunCleaned, "exitCode": 0, "cancelRequested": true, "orchestrator": bson.M{"timedOut": true}}, true},
		{bson.M{"state": runnermodel.RunFailed}, false},
		{bson.M{"state": runnermodel.RunExited, "exitCode": -1}, false},
	} {
		id := bson.NewObjectID()
		c.host["_id"], c.host["tenantID"], c.host["taskID"] = id, r.tenant, bson.NewObjectID()
		r.insert("agent_runs", c.host)
		require.NoError(t, store.AddRun(r.ctx, &model.Run{ProjectID: r.project, RunID: id, Role: model.RoleOrchestrator, At: r.now}))
		ids = append(ids, id)
		if c.handled {
			want = append(want, id)
		}
	}
	got, err := r.events.Handled(r.ctx, ids)
	require.NoError(t, err)
	assert.ElementsMatch(t, want, got)
}
