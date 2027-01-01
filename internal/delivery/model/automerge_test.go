package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// headOf is an entry about one of many heads of a task.
func headOf(n int, outcome string, at time.Time) *AutoMerge {
	a := &AutoMerge{Repo: "a/b", Number: n, SHA: fmt.Sprint("s", n), Outcome: outcome, At: at}
	if outcome == AutoMergeMerging {
		a.Attempt = bson.NewObjectID()
	}
	return a
}

// The oldest of a full history starts to merge: new heads take the place of the
// others, and the verdict from before the merge comes back when it stops.
func TestAutoMerges_AFullHistoryKeepsTheMergeThatGoesOn(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d := &Delivery{}
	for n := range MaxAutoMerges {
		require.NoError(t, d.Settle(headOf(n, AutoMergeWaiting, at)))
	}
	merging := headOf(0, AutoMergeMerging, at)
	require.NoError(t, d.StartMerging(merging))
	for n := range 2 * MaxAutoMerges {
		require.NoError(t, d.Settle(headOf(100+n, AutoMergeNotMerged, at)))
	}
	assert.Len(t, d.AutoMerges, MaxAutoMerges)
	require.True(t, d.Busy("a/b", 0, "s0", at))
	require.NoError(t, d.StopMerging(merging))
	assert.Equal(t, AutoMergeWaiting, d.FindAutoMerge("a/b", 0, "s0").Outcome)
}

// Looks are busy with every head of a full history: another head waits, and a
// merge that is over is recorded all the same.
func TestAutoMerges_AllBusy(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d := &Delivery{}
	for n := range MaxAutoMerges {
		require.NoError(t, d.StartMerging(headOf(n, AutoMergeMerging, at)))
	}
	assert.Error(t, d.StartMerging(headOf(50, AutoMergeMerging, at)))
	assert.Error(t, d.Settle(headOf(50, AutoMergeNotMerged, at)))
	assert.NoError(t, d.StartMerging(headOf(1, AutoMergeMerging, at)), "a head that has its place")

	d.SetAutoMerge(headOf(51, AutoMergeMerged, at))
	assert.Len(t, d.AutoMerges, MaxAutoMerges+1)
	assert.NotNil(t, d.FindAutoMerge("a/b", 51, "s51"))
	assert.NotNil(t, d.FindAutoMerge("a/b", 0, "s0"))

	later := at.Add(mergeCall)
	require.NoError(t, d.Settle(headOf(52, AutoMergeNotMerged, later)))
	assert.Len(t, d.AutoMerges, MaxAutoMerges+2, "calls without an answer take no place")
	assert.NotNil(t, d.FindAutoMerge("a/b", 1, "s1"))
}

// While a look tells the task its verdict no merge starts and no other verdict is
// written; only that look ends it, or its age.
func TestAutoMerges_Telling(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d, first, other := &Delivery{}, headOf(1, AutoMergeNotMerged, at), headOf(1, AutoMergeCheckFailed, at)
	first.Telling, other.Telling = bson.NewObjectID(), bson.NewObjectID()
	require.NoError(t, d.Settle(first))
	assert.Error(t, d.Settle(other))
	assert.Error(t, d.StartMerging(headOf(1, AutoMergeMerging, at)))
	assert.Error(t, d.Told(other))
	assert.NoError(t, d.Told(first))
	assert.Error(t, d.Told(first), "only once")
	assert.NoError(t, d.StartMerging(headOf(1, AutoMergeMerging, at)))

	d = &Delivery{}
	require.NoError(t, d.Settle(first))
	assert.NoError(t, d.StartMerging(headOf(1, AutoMergeMerging, at.Add(mergeCall))), "the look that told it died")
}

// GitHub refuses an attempt late, while a look tells the task that nobody knows how the
// merge ended: the hold of that look stays, also without any attempt, and only that look ends it.
func TestStopMerging_LeavesTheHold(t *testing.T) {
	now := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	attempt := func() *AutoMerge {
		return &AutoMerge{Repo: "acme/shop", Number: 7, SHA: "a1", Outcome: AutoMergeMerging, At: now, Attempt: bson.NewObjectID()}
	}
	d, merged, refused := &Delivery{}, attempt(), attempt()
	require.NoError(t, d.StartMerging(merged))
	require.NoError(t, d.StartMerging(refused))
	now = now.Add(mergeCall)
	by := bson.NewObjectID()
	require.NoError(t, d.HoldUnanswered("acme/shop", 7, by, now))
	assert.Error(t, d.HoldUnanswered("acme/shop", 7, bson.NewObjectID(), now), "one look at a time")
	require.NoError(t, d.StopMerging(refused))
	assert.Equal(t, merged.Attempt, d.FindAutoMerge("acme/shop", 7, "a1").Attempt)
	assert.True(t, d.UnansweredTold("acme/shop", 7, now.Add(time.Minute)))
	require.NoError(t, d.StopMerging(merged))
	assert.Empty(t, d.AutoMerges)
	assert.Error(t, d.StartMerging(attempt()), "nobody merges it meanwhile")
	assert.Error(t, d.LeaveUnanswered(bson.NewObjectID()))
	assert.NoError(t, d.LeaveUnanswered(by))
	assert.False(t, d.UnansweredTold("acme/shop", 7, now.Add(time.Minute)))
}
