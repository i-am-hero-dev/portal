//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// seatsStuck is what stands still at a moment, as "kind key session".
func (r *handRig) seatsStuck(at time.Time) []string {
	r.t.Helper()
	events, err := r.events.Stuck(r.ctx, &orchestrator.StuckQuery{ProjectID: r.project, ProjectKey: "DEMO", Goal: "DEMO-1", At: at})
	require.NoError(r.t, err)
	var out []string
	for _, e := range events {
		out = append(out, strings.TrimSpace(string(e.Kind)+" "+e.TaskKey+" "+e.SessionID))
	}
	return out
}

// seatsBind has a session bound to the task whose last event was at a moment.
func (r *handRig) seatsBind(k *taskmodel.Task, session string, closed bool, last time.Time) {
	r.insert("agent_session_tasks", bson.M{"tenantID": r.tenant, "sessionID": session, "taskID": k.ID, "taskKey": k.Key, "from": k.CreatedAt})
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": session, "taskID": k.ID, "closed": closed, "lastEventAt": last})
}

func (r *handRig) seatsActive(at time.Time, sessions ...string) {
	r.t.Helper()
	_, err := r.ses.Collection("agent_sessions").UpdateMany(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": bson.M{"$in": sessions}}, bson.M{"$set": bson.M{"lastEventAt": at}})
	require.NoError(r.t, err)
}

func (r *handRig) seatsInReview(key, reviewer string, at time.Time) *taskmodel.Task {
	return r.put(key, taskmodel.StatusReview, "", func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedAt: at.Add(-6 * time.Hour)}}
		k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "Codex", SessionID: reviewer, ExpiresAt: at.Add(-4 * time.Hour)}
	})
}

// A session works on although its claim ran out: that is not nobody. One that
// was closed, or has done nothing for a while, does not count.
func TestWake_ABoundSessionWorksWithoutAClaim(t *testing.T) {
	r := newHand(t)
	ran := r.now.Add(-2 * time.Hour)
	at := r.now.Add(62 * time.Minute)
	expired := func(k *taskmodel.Task) { k.Claim = &taskmodel.Claim{ActorID: "bob", ExpiresAt: ran} }
	r.seatsBind(r.put("DEMO-20", taskmodel.StatusInProgress, "", expired), "at-work", false, at.Add(-time.Minute))
	r.insert("orchestrator_runs", bson.M{"tenantID": r.tenant, "projectID": r.project, "runID": bson.NewObjectID(), "role": "executor", "taskKey": "DEMO-20", "at": ran, "endedAt": ran})
	late := r.put("DEMO-21", taskmodel.StatusInProgress, "", func(k *taskmodel.Task) {
		k.Assignment = &taskmodel.Assignment{SessionID: "late", AssignedAt: ran, ExpiresAt: ran.Add(time.Minute)}
	})
	r.seatsBind(late, "late", false, at.Add(-time.Minute))
	assert.Empty(t, r.seatsStuck(at))

	r.seatsBind(r.put("DEMO-22", taskmodel.StatusInProgress, "", expired), "silent", false, at.Add(-20*time.Minute))
	r.seatsBind(r.put("DEMO-23", taskmodel.StatusInProgress, "", expired), "closed", true, at.Add(-20*time.Minute))
	r.insert("agent_stalls", bson.M{"tenantID": r.tenant, "sessionID": "silent", "taskKey": "DEMO-22", "detectedAt": ran})
	next := at.Add(62 * time.Minute)
	r.seatsActive(next.Add(-time.Minute), "at-work", "late")
	got := r.seatsStuck(next)
	assert.Len(t, got, 3, got)
	for _, want := range []string{"nobody DEMO-22", "stuck DEMO-22 silent", "nobody DEMO-23"} {
		assert.Contains(t, got, want)
	}
}

// The time of a review ran out and its reviewer is still at it: that is a
// review. After 15 minutes of silence it is none. The author does not count.
func TestWake_AReviewerStillAtWork(t *testing.T) {
	r := newHand(t)
	at := r.now.Add(62 * time.Minute)
	r.seatsBind(r.seatsInReview("DEMO-20", "busy", r.now), "busy", false, at.Add(-14*time.Minute))
	assert.Empty(t, r.seatsStuck(at), "14 minutes of silence")
	later := at.Add(62 * time.Minute)
	assert.Equal(t, []string{"unreviewed DEMO-20"}, r.seatsStuck(later), "silent for longer than 15 minutes")

	r.seatsBind(r.seatsInReview("DEMO-21", "gone", r.now), "author", false, later.Add(-time.Minute))
	assert.Contains(t, r.seatsStuck(later), "unreviewed DEMO-21", "only its author is at work")

	// A Codex reviewer claims nothing, so it is bound to no task.
	turn := func(session string, more bson.M) {
		doc := bson.M{"tenantID": r.tenant, "sessionID": session, "lastEventAt": later.Add(-time.Minute)}
		for k, v := range more {
			doc[k] = v
		}
		r.insert("agent_sessions", doc)
	}
	r.seatsInReview("DEMO-22", "codex", r.now)
	turn("codex", nil)
	assert.NotContains(t, r.seatsStuck(later), "unreviewed DEMO-22", "it is in the middle of its turn")

	r.seatsInReview("DEMO-23", "rests", r.now)
	turn("rests", bson.M{"endedAt": later.Add(-time.Minute)})
	r.seatsInReview("DEMO-24", "moved", r.now)
	turn("moved", nil)
	r.put("DEMO-25", taskmodel.StatusReview, "", func(k *taskmodel.Task) {
		k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "Codex", SessionID: "moved", ExpiresAt: later.Add(time.Hour)}
	})
	next := later.Add(time.Second)
	got := r.seatsStuck(next)
	for _, want := range []string{"unreviewed DEMO-23", "unreviewed DEMO-24"} {
		assert.Contains(t, got, want)
	}
	assert.NotContains(t, got, "unreviewed DEMO-25")
	assert.Contains(t, r.seatsStuck(later.Add(62*time.Minute)), "unreviewed DEMO-22")
}

// A session that reviews a task of another project now, and is still bound to the
// one it had before: nobody is at that one, in review or in progress, and it does
// not matter that the session is busy.
func TestWake_AStaleBindingIsNobody(t *testing.T) {
	for name, tc := range map[string]struct{ status, want string }{
		"in review":   {taskmodel.StatusReview, "unreviewed DEMO-20"},
		"in progress": {taskmodel.StatusInProgress, "nobody DEMO-20"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			at := r.now.Add(62 * time.Minute)
			old := r.put("DEMO-20", tc.status, "", func(k *taskmodel.Task) {
				k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusTodo, To: tc.status, ChangedAt: r.now.Add(-6 * time.Hour)}}
				if tc.status == taskmodel.StatusReview {
					k.ReviewHold = &taskmodel.ReviewHold{Reviewer: "Codex", SessionID: "codex", ExpiresAt: r.now.Add(-4 * time.Hour)}
				}
			})
			r.seatsBind(old, "codex", false, at.Add(-time.Minute))
			next := r.put("NEXT-3", taskmodel.StatusReview, "", func(k *taskmodel.Task) { k.ProjectID = bson.NewObjectID() })
			assert.Empty(t, r.seatsStuck(at), "it is at work on the task it is bound to")

			r.change(next, bson.M{"reviewHold": taskmodel.ReviewHold{Reviewer: "Codex", SessionID: "codex", StartedAt: at, ExpiresAt: at.Add(2 * time.Hour)}})
			later := at.Add(62 * time.Minute) // the review goes on, the last event was a minute ago
			r.seatsActive(later.Add(-time.Minute), "codex")
			got := r.seatsStuck(later)
			assert.Contains(t, got, tc.want)
			assert.NotContains(t, strings.Join(got, "; "), "NEXT-3")
		})
	}
}
