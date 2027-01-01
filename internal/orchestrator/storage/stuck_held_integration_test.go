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
	"iamhero.dev/pkg/utc"
)

// heldMain reports whether the check at at says that nobody works on DEMO-2, whose
// commit holds main.
func (r *handRig) heldMain(at time.Time) bool {
	r.t.Helper()
	holds := &model.Event{Kind: model.EventHoldsMain, At: r.now.Add(-time.Hour), SHA: handSHA, Detail: "not_reviewed", TaskKey: "DEMO-2"}
	found, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", Goal: "DEMO-1", At: at, Holds: holds, HoldsTasks: []string{"DEMO-2"}})
	require.NoError(r.t, err)
	for _, e := range found {
		if e.Kind == model.EventHoldsMain {
			assert.Equal(r.t, "DEMO-2", e.TaskKey)
			assert.Equal(r.t, handSHA, e.SHA)
			return true
		}
	}
	return false
}

// A commit that holds the release is stuck when nobody works on its tasks.
func TestWake_ACommitHoldsMain(t *testing.T) {
	r := newHand(t)
	task := r.put("DEMO-2", taskmodel.StatusDone, "", func(k *taskmodel.Task) {
		k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "carol", ExpiresAt: r.now.Add(90 * time.Minute)}
	})
	assert.False(t, r.heldMain(r.now.Add(62*time.Minute)), "somebody reviews it")
	r.change(task, bson.M{"reviewHold": nil})
	at := r.now.Add(62 * time.Minute)
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "fixer", "taskID": task.ID, "taskKey": task.Key, "from": task.CreatedAt})
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "fixer", "taskID": task.ID, "lastEventAt": at.Add(-time.Minute)})
	assert.False(t, r.heldMain(at), "a session works on it, although it is closed")
	assert.True(t, r.heldMain(at.Add(62*time.Minute)))
}

// A Codex reviewer claims nothing, and its time ran out while it still reads.
func TestWake_ACommitHoldsMainAndItsReviewerIsAtWork(t *testing.T) {
	for _, status := range []string{taskmodel.StatusReview, taskmodel.StatusDone} {
		t.Run(status, func(t *testing.T) {
			r := newHand(t)
			r.put("DEMO-2", status, "", func(k *taskmodel.Task) {
				k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "Codex", SessionID: "codex", ExpiresAt: r.now.Add(-4 * time.Hour)}
			})
			r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "codex", "lastEventAt": r.now.Add(-14 * time.Minute)})
			assert.False(t, r.heldMain(r.now), "14 minutes of silence")
			assert.True(t, r.heldMain(r.now.Add(62*time.Minute)), "silent for longer than 15 minutes")
		})
	}
}

// It went on to the review of a closed task: DEMO-2 has nobody.
func TestWake_ACommitHoldsMainAndItsReviewerWentOn(t *testing.T) {
	gone := utc.Now()
	for name, tc := range map[string]struct {
		other func(k *taskmodel.Task)
		stuck bool
		bound bool // still to DEMO-2
	}{
		"to a task of this project":    {func(*taskmodel.Task) {}, true, false},
		"to a task of another project": {func(k *taskmodel.Task) { k.ProjectID, k.Key = bson.NewObjectID(), "NEXT-3" }, true, false},
		"there, and is still bound":    {func(k *taskmodel.Task) { k.ProjectID, k.Key = bson.NewObjectID(), "NEXT-3" }, true, true},
		"not to a deleted task":        {func(k *taskmodel.Task) { k.DeletedAt = &gone }, false, false},
		"not to another person's task": {func(k *taskmodel.Task) { k.TenantID += "-bob" }, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			held := func(ends time.Duration) *taskmodel.ReviewHold {
				return &taskmodel.ReviewHold{Reviewer: "Codex", SessionID: "codex", ExpiresAt: r.now.Add(ends)}
			}
			was := r.put("DEMO-2", taskmodel.StatusDone, "", func(k *taskmodel.Task) { k.ReviewHold = held(-4 * time.Hour) })
			r.put("DEMO-3", taskmodel.StatusDone, "", func(k *taskmodel.Task) {
				k.ReviewHold = held(time.Hour)
				tc.other(k)
			})
			session := bson.M{"tenantID": r.tenant, "sessionID": "codex", "lastEventAt": r.now.Add(-time.Minute)}
			if tc.bound {
				session["taskID"] = was.ID
				r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": "codex", "taskID": was.ID, "taskKey": was.Key, "from": was.CreatedAt})
			}
			r.insert("agent_sessions", session)
			assert.Equal(t, tc.stuck, r.heldMain(r.now))
		})
	}
}
