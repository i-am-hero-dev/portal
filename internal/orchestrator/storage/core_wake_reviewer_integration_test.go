//go:build integration

package storage_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator/model"
	runnermodel "iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// coreReviewer is the session "rev", which only reviews, and ends a turn.
type coreReviewer struct {
	*handRig
	at time.Time
}

func newCoreReviewer(t *testing.T) *coreReviewer {
	r := &coreReviewer{handRig: newHand(t)}
	r.at = r.now
	r.insert("agent_sessions", bson.M{"tenantID": r.tenant, "sessionID": "rev"})
	return r
}

// turnEnds returns the task it is told to review now, "" for none.
func (r *coreReviewer) turnEnds() string {
	r.t.Helper()
	r.at = r.at.Add(time.Minute)
	_, err := r.ses.Collection("agent_sessions").UpdateMany(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "rev"}, bson.M{"$set": bson.M{"endedAt": r.at}})
	require.NoError(r.t, err)
	got := r.coreKind(coreQuery{since: r.at.Add(-time.Second), until: r.at.Add(time.Second), sessions: []string{"rev"}, reviewers: []string{"rev"}}, model.EventReviewer)
	if len(got) == 0 {
		return ""
	}
	require.Len(r.t, got, 1)
	return got[0].TaskKey
}

// A reviewer that ends its turn gets the next review that nobody has.
func TestWake_AReviewerIsFree(t *testing.T) {
	r := newCoreReviewer(t)
	old := func(key string, ago time.Duration) *taskmodel.Task { return r.coreInReview(key, r.now.Add(-ago)) }
	hold := func(session string) *taskmodel.ReviewHold {
		return &taskmodel.ReviewHold{ID: bson.NewObjectID(), Reviewer: "Codex", SessionID: session, ExpiresAt: r.now.Add(48 * time.Hour)}
	}
	assert.Empty(t, r.turnEnds(), "nothing waits")

	next, other := old("DEMO-2", 3*time.Hour), old("DEMO-3", 3*time.Hour)
	r.change(other, bson.M{"reviewHold": hold("rev")})
	assert.Empty(t, r.turnEnds(), "it is in the middle of a review")
	r.change(other, bson.M{"status": taskmodel.StatusDone, "reviewHold": nil})
	r.change(next, bson.M{"reviewHold": hold("another")})
	assert.Empty(t, r.turnEnds(), "somebody else reviews it")
	r.change(next, bson.M{"reviewHold": nil})
	assert.Equal(t, "DEMO-2", r.turnEnds())
	r.coreTold(r.at, true, model.Reason{Kind: model.EventReviewer, TaskKey: "DEMO-2", Who: "rev"})
	assert.Empty(t, r.turnEnds(), "a run was told of it and left it")

	r.insert("task_comments", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": next.ID, "type": "review", "createdAt": r.now.Add(-2 * time.Hour), "review": bson.M{"verdict": taskmodel.ReviewOK}})
	assert.Empty(t, r.turnEnds(), "it has an ok and waits for something else")

	asks := old("DEMO-4", 3*time.Hour)
	r.change(asks, bson.M{"questions": bson.A{taskmodel.Question{ID: "q1", Text: "Which one?"}}})
	assert.Empty(t, r.turnEnds(), "it waits for the owner")
	r.change(asks, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusReview})
	r.reports(asks, "a1b2c3d4", r.now.Add(-time.Hour))
	auto := bson.NewObjectID()
	r.insert("agent_runs", bson.M{"_id": auto, "tenantID": r.tenant, "taskID": asks.ID, "state": runnermodel.RunRunning, "review": bson.M{"reaction": bson.NewObjectID()}})
	assert.Empty(t, r.turnEnds(), "iamhero reviews it by itself")
	_, err := r.ses.Collection("agent_runs").UpdateByID(r.ctx, auto, bson.M{"$set": bson.M{"state": runnermodel.RunCleaned}})
	require.NoError(t, err)
	assert.Equal(t, "DEMO-4", r.turnEnds(), "its commit holds the release")
	r.coreTold(r.at, true, model.Reason{Kind: model.EventReviewer, TaskKey: "DEMO-4", Who: "rev"})

	bare := old("DEMO-5", 3*time.Hour)
	r.change(bare, bson.M{"status": taskmodel.StatusHold, "heldFrom": taskmodel.StatusReview})
	assert.Empty(t, r.turnEnds(), "on hold, and it holds no release")
	old("DEMO-6", 3*time.Hour)
	old("DEMO-7", 4*time.Hour)
	assert.Equal(t, "DEMO-7", r.turnEnds(), "it was handed over first")
}

// A push after the ok, and after a run was told of the task, is new work.
func TestWake_AReviewerIsFreeAndAPullRequestWasPushed(t *testing.T) {
	r := newCoreReviewer(t)
	head, pushed := strings.Repeat("a", 40), strings.Repeat("b", 40)
	task := r.coreInReview("DEMO-2", r.now.Add(-3*time.Hour))
	r.insert("task_deliveries", bson.M{
		"tenantID": r.tenant, "taskID": task.ID, "taskKey": "DEMO-2",
		"branches": bson.A{bson.M{"repo": "acme/app", "name": "hero/DEMO-2", "lastSHA": head, "at": r.now.Add(-3 * time.Hour)}},
		"prs":      bson.A{bson.M{"repo": "acme/app", "number": 7, "state": "open", "branch": "hero/DEMO-2", "headSHA": head}},
	})
	r.insert("task_comments", bson.M{"_id": bson.NewObjectID(), "tenantID": r.tenant, "taskID": task.ID, "type": "review", "createdAt": r.now.Add(-3 * time.Hour), "review": bson.M{"verdict": taskmodel.ReviewOK, "sha": head}})
	assert.Empty(t, r.turnEnds(), "its last commit has an ok")
	push := func(sha string) {
		_, err := r.ses.Collection("task_deliveries").UpdateMany(r.ctx, bson.M{"taskID": task.ID}, bson.M{"$set": bson.M{"prs.0.headSHA": sha, "branches.0.lastSHA": sha, "branches.0.at": r.at}})
		require.NoError(t, err)
	}
	push(pushed)
	assert.Equal(t, "DEMO-2", r.turnEnds(), "nobody has read the new one")
	r.coreTold(r.at, true, model.Reason{Kind: model.EventReviewer, TaskKey: "DEMO-2", Who: "rev"})
	assert.Empty(t, r.turnEnds(), "a run was told of it")
	push(strings.Repeat("c", 40))
	assert.Equal(t, "DEMO-2", r.turnEnds(), "but not of the next one")
}

// A hand-over to a reviewer that has been free for a while is the event of the
// hand-over alone.
func TestWake_AHandOverToAFreeReviewer(t *testing.T) {
	r := newCoreReviewer(t)
	_, err := r.ses.Collection("agent_sessions").UpdateMany(r.ctx, bson.M{"tenantID": r.tenant, "sessionID": "rev"}, bson.M{"$set": bson.M{"endedAt": r.now}})
	require.NoError(t, err)
	r.coreInReview("DEMO-2", r.now.Add(5*time.Minute))
	got := r.coreSee(coreQuery{since: r.now.Add(-time.Minute), until: r.now.Add(10 * time.Minute), sessions: []string{"rev"}, reviewers: []string{"rev"}})
	assert.Equal(t, []string{"review DEMO-2"}, got)
}
