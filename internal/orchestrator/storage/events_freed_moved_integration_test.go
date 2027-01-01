//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// A task moved to in progress by somebody else, not from review, with nobody on it, can be
// started once; the orchestrator's own move, or a move with a holder (claim_task), is no
// start; a move and a back of one task are one start.
func TestWake_AMoveToInProgressWithNoHolderCanBeStarted(t *testing.T) {
	r := newFreed(t)
	own := bson.NewObjectID()
	r.insert("api_tokens", bson.M{"_id": own, "tenantID": r.tenant, "runID": "r1", "runRole": "orchestrator", "projectID": r.project.Hex()})
	r.stepped("DEMO-50", taskmodel.StatusTodo, taskmodel.StatusInProgress, "bob")
	r.stepped("DEMO-51", taskmodel.StatusTodo, taskmodel.StatusInProgress, own.Hex()+"#abc")
	claimed := r.stepped("DEMO-52", taskmodel.StatusTodo, taskmodel.StatusInProgress, "carol")
	r.change(claimed, bson.M{"claim": taskmodel.Claim{ActorID: "carol", ClaimedAt: r.at(), ExpiresAt: r.at().Add(time.Hour)}})
	both := r.stepped("DEMO-53", taskmodel.StatusTodo, taskmodel.StatusInProgress, "bob")
	r.change(both, bson.M{"statusHistory": append(r.task(both).StatusHistory,
		taskmodel.StatusChange{From: taskmodel.StatusInProgress, To: taskmodel.StatusReview, ChangedBy: "bob", ChangedAt: r.at().Add(time.Millisecond)},
		taskmodel.StatusChange{From: taskmodel.StatusReview, To: taskmodel.StatusInProgress, ChangedBy: "dave", ChangedAt: r.at().Add(2 * time.Millisecond)})})

	r.skip += freedLater
	events := r.look()
	for key, want := range map[string]int{"DEMO-50": 1, "DEMO-51": 0, "DEMO-52": 0, "DEMO-53": 1} {
		assert.Equal(t, want, canStart(events, key), key)
	}
	r.skip += freedLater
	events = r.look()
	assert.Zero(t, canStart(events, "DEMO-50")+canStart(events, "DEMO-53"), "the next window tells it no more")
}

// A move with a holder (claim_task), a snooze (in progress to in progress) and the
// orchestrator's own move wake no run.
func TestWake_AClaimedMoveOrASnoozeWakesNothing(t *testing.T) {
	r := newFreed(t)
	claimed := r.stepped("DEMO-60", taskmodel.StatusTodo, taskmodel.StatusInProgress, "carol")
	r.change(claimed, bson.M{"claim": taskmodel.Claim{ActorID: "carol", ClaimedAt: r.at(), ExpiresAt: r.at().Add(time.Hour)}})
	r.stepped("DEMO-61", taskmodel.StatusInProgress, taskmodel.StatusInProgress, "system")
	r.skip += freedLater
	assert.Empty(t, noisy(r.look()))
}

// A run was told that a standing back is free. Somebody puts it to todo, and later moves it
// to in progress again with nobody on it: that move is news, told once.
func TestWake_AToldBackMovedBackToInProgressIsToldAgainOnce(t *testing.T) {
	r := newFreed(t)
	k := r.back("DEMO-81", "")
	r.skip += freedLater
	require.Equal(t, 1, canStart(r.look(), "DEMO-81"))
	r.skip += time.Minute
	r.moves(k, taskmodel.StatusInProgress, taskmodel.StatusTodo)
	r.skip += time.Minute
	require.Zero(t, r.next("DEMO-82"))
	r.skip += time.Minute
	r.moves(k, taskmodel.StatusTodo, taskmodel.StatusInProgress)
	r.skip += freedLater
	assert.Equal(t, 1, canStart(r.look(), "DEMO-81"))
	r.skip += time.Minute
	assert.Zero(t, r.next("DEMO-83"))
}

// The same through review, with no new report or verdict.
func TestWake_AToldBackThroughReviewToInProgressIsToldAgainOnce(t *testing.T) {
	r := newFreed(t)
	k := r.back("DEMO-81", "")
	r.skip += freedLater
	require.Equal(t, 1, canStart(r.look(), "DEMO-81"))
	r.skip += time.Minute
	r.moves(k, taskmodel.StatusInProgress, taskmodel.StatusReview)
	r.skip += time.Minute
	r.moves(k, taskmodel.StatusReview, taskmodel.StatusInProgress)
	r.skip += freedLater
	assert.Equal(t, 1, canStart(r.look(), "DEMO-81"))
	r.skip += time.Minute
	assert.Zero(t, r.next("DEMO-83"))
}
