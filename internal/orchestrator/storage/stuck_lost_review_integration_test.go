//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// lostReview stores a hosted review of a commit of k that ended without a verdict at a moment.
func (r *handRig) lostReview(k *taskmodel.Task, project bson.ObjectID, at time.Time) {
	r.insert("agent_runs", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": k.ID, "taskKey": k.Key, "state": runnermodel.RunCleaned, "reason": "attach keeper: context deadline exceeded", "updatedAt": at,
		"reviewCommit": bson.M{"reviewID": bson.NewObjectID(), "projectID": project, "sha": handSHA, "noVerdict": true, "noVerdictAt": at}})
}

// A lost review is an event of its project, with the reason.
func TestBetween_AReviewEndedWithoutAVerdict(t *testing.T) {
	r := newHand(t)
	k := r.stuckPut("DEMO-2", taskmodel.StatusReview, nil)
	other := r.stuckPut("DEMO-3", taskmodel.StatusReview, nil)
	r.lostReview(k, r.project, r.now)
	r.lostReview(other, bson.NewObjectID(), r.now) // a review of another project
	got := r.stuckEvents()
	ev := got[string(model.EventNoVerdict)+" DEMO-2"]
	assert.Equal(t, "attach keeper: context deadline exceeded", ev.Detail)
	assert.Equal(t, handSHA, ev.SHA)
	assert.NotContains(t, got, string(model.EventNoVerdict)+" DEMO-3")
}

// The commit of a closed task may hold the release; one lost before the close does not matter.
func TestBetween_ALostReviewOfAClosedTask(t *testing.T) {
	r := newHand(t)
	k := r.closedNow("DEMO-2", nil)
	key := string(model.EventNoVerdict) + " DEMO-2"
	r.lostReview(k, r.project, r.now.Add(-time.Second))
	assert.NotContains(t, r.stuckEvents(), key, "it was closed after that")
	r.lostReview(k, r.project, r.now.Add(time.Second))
	assert.Contains(t, r.stuckEvents(), key)
}

// A task in review whose review was lost stands still since the newest such end: news also
// to a run that was told of the task before.
func TestStuck_SinceTheLostReview(t *testing.T) {
	r := newHand(t)
	handed := r.now.Add(-3 * time.Hour).Truncate(time.Millisecond)
	k := r.stuckPut("DEMO-2", taskmodel.StatusReview, func(k *taskmodel.Task) {
		k.StatusHistory = []taskmodel.StatusChange{{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedAt: handed}}
	})
	r.reports(k, handSHA, handed)
	at := func() time.Time { return r.stuckAt(r.now, "DEMO-1")["DEMO-2"].At }
	assert.Equal(t, model.EventUnreviewed, r.stuckAt(r.now, "DEMO-1")["DEMO-2"].Kind)
	assert.WithinDuration(t, handed, at(), time.Millisecond)
	for _, ago := range []time.Duration{2 * time.Hour, time.Hour} {
		lost := r.now.Add(-ago).Truncate(time.Millisecond)
		r.lostReview(k, r.project, lost)
		assert.WithinDuration(t, lost, at(), time.Millisecond)
	}
}
