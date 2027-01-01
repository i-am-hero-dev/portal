package model

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// A verdict over a merge call without an answer keeps the call. Only a look that found the
// pull request open once the call was over knows that it did not merge.
func TestSettle_KeepsAnUnansweredMerge(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		seen time.Time
		kept bool
	}{
		"the pull request was not read":      {kept: true},
		"open while the call could go on":    {seen: at.Add(mergeCall - time.Millisecond), kept: true},
		"open at the moment it was over":     {seen: at.Add(mergeCall)},
		"open long after the call was over":  {seen: at.Add(time.Hour)},
		"open before the call was even sent": {seen: at.Add(-time.Second), kept: true},
	} {
		t.Run(name, func(t *testing.T) {
			d := &Delivery{}
			sent := headOf(1, AutoMergeMerging, at)
			require.NoError(t, d.StartMerging(sent))
			verdict := headOf(1, AutoMergeNotMerged, at.Add(2*time.Hour))
			require.NoError(t, d.Settle(verdict))
			assert.Equal(t, !tc.kept, d.NotMergedAt("a/b", 1, tc.seen))
			assert.Equal(t, AutoMergeNotMerged, d.FindAutoMerge("a/b", 1, "s1").Outcome)
			if !tc.kept {
				assert.Nil(t, d.Sent("a/b", 1, "s1"))
				return
			}
			assert.Equal(t, sent, d.Sent("a/b", 1, "s1"))

			next := headOf(1, AutoMergeMerging, at.Add(3*time.Hour))
			require.NoError(t, d.StartMerging(next))
			require.NoError(t, d.StopMerging(next))
			assert.Equal(t, AutoMergeNotMerged, d.FindAutoMerge("a/b", 1, "s1").Outcome)
			assert.Equal(t, sent, d.Sent("a/b", 1, "s1"), "also after a merge that was taken back")
		})
	}
}

// Whatever fills the history, no merge call without an answer is dropped and no new head
// waits for one. Once such a call is forgotten, its entry counts and drops like the others.
func TestAutoMerges_AFullHistoryKeepsAnUnansweredMerge(t *testing.T) {
	for name, tc := range map[string]struct{ calls, busy int }{
		"one call, verdicts":        {calls: 1},
		"one call, the others busy": {calls: 1, busy: MaxAutoMerges - 1},
		"only calls":                {calls: MaxAutoMerges},
		"more calls than places":    {calls: MaxAutoMerges + 5},
	} {
		t.Run(name, func(t *testing.T) {
			at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			d := &Delivery{}
			for n := range tc.calls {
				require.NoError(t, d.StartMerging(headOf(n, AutoMergeMerging, at.Add(time.Duration(n)*time.Hour))))
			}
			at = at.Add(1000 * time.Hour)
			for n := range tc.calls {
				if n%2 == 0 {
					require.NoError(t, d.Settle(headOf(n, AutoMergeNotMerged, at)))
				}
			}
			for n := range tc.busy {
				require.NoError(t, d.StartMerging(headOf(500+n, AutoMergeMerging, at)))
			}
			for n := range 2 * MaxAutoMerges {
				require.NoError(t, d.Settle(headOf(100+n, AutoMergeNotMerged, at)))
			}
			assert.Len(t, d.AutoMerges, MaxAutoMerges+tc.calls)
			for n := range tc.calls {
				assert.NotNil(t, d.Sent("a/b", n, fmt.Sprint("s", n)))
				require.True(t, d.NotMergedAt("a/b", n, at))
			}
			require.NoError(t, d.Settle(headOf(999, AutoMergeNotMerged, at)))
			assert.Len(t, d.AutoMerges, MaxAutoMerges)
		})
	}
}

// What goes of the entries of one pull request that is seen open: every call that is over,
// at any head and wherever it lies, and nothing else.
func TestNotMergedAt(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	seen := at.Add(time.Hour)
	d := &Delivery{}
	at2 := func(n int, sha string, sentAt time.Time) *AutoMerge {
		e := headOf(n, AutoMergeMerging, sentAt)
		e.SHA = sha
		return e
	}
	require.NoError(t, d.Settle(&AutoMerge{Repo: "a/b", Number: 1, SHA: "judged", Outcome: AutoMergeConflict, At: at}))
	require.NoError(t, d.StartMerging(at2(1, "alone", at)))
	require.NoError(t, d.StartMerging(at2(1, "judged", at)))
	require.NoError(t, d.StartMerging(at2(1, "live", at)))
	live := at2(1, "live", seen)
	require.NoError(t, d.StartMerging(live))
	require.NoError(t, d.StartMerging(at2(2, "other", at)))
	told := bson.NewObjectID()
	d.Unanswered = []UnansweredHold{{Repo: "a/b", Number: 1, By: told, Since: seen}}

	require.True(t, d.NotMergedAt("a/b", 1, seen))

	assert.Nil(t, d.FindAutoMerge("a/b", 1, "alone"))
	assert.Equal(t, AutoMergeConflict, d.FindAutoMerge("a/b", 1, "judged").Outcome, "the verdict from before is back")
	assert.Equal(t, live.Attempt, d.FindAutoMerge("a/b", 1, "live").Attempt)
	assert.Empty(t, d.FindAutoMerge("a/b", 1, "live").Under)
	assert.NotNil(t, d.Sent("a/b", 2, "other"), "another pull request")
	assert.True(t, d.UnansweredTold("a/b", 1, seen), "the look that tells the task holds the pull request")
	assert.NoError(t, d.LeaveUnanswered(told))
	assert.False(t, d.NotMergedAt("a/b", 1, seen))
}

// A look says "not merged" of an old head. A merge of a newer one starts after that, so
// that its news is the last word.
func TestStartMerging_WaitsWhileAnotherHeadIsTold(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d := &Delivery{}
	old := &AutoMerge{Repo: "a/b", Number: 1, SHA: "old", Outcome: AutoMergeNotMerged, At: at, Telling: bson.NewObjectID()}
	require.NoError(t, d.Settle(old))
	merge := func(number int, now time.Time) error {
		return d.StartMerging(&AutoMerge{Repo: "a/b", Number: number, SHA: "new", Outcome: AutoMergeMerging, At: now, Attempt: bson.NewObjectID()})
	}
	assert.ErrorIs(t, merge(1, at), ErrBusy)
	assert.NoError(t, merge(2, at), "another pull request")
	dead := *d
	dead.AutoMerges = append([]AutoMerge(nil), d.AutoMerges...)
	require.NoError(t, d.Told(old))
	assert.NoError(t, merge(1, at))
	*d = dead
	assert.NoError(t, merge(1, at.Add(mergeCall)), "the look that told it died")
}

func TestSettle_NotOverAKnownMerge(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d := &Delivery{PRs: []PR{{Repo: "a/b", Number: 1, State: PRMerged, HeadSHA: "new"}, {Repo: "a/b", Number: 2, State: PRClosed}}}
	for number, want := range map[int]bool{1: false, 2: true, 3: true} {
		assert.Equal(t, want, d.Settle(&AutoMerge{Repo: "a/b", Number: number, SHA: "old", Outcome: AutoMergeCheckFailed, At: at}) == nil, number)
	}
}

// A look is still judging an old head when the merge of a newer one is sent.
func TestSettle_WaitsForAMergeOfAnotherHead(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	d := &Delivery{}
	require.NoError(t, d.StartMerging(&AutoMerge{Repo: "a/b", Number: 1, SHA: "new", Outcome: AutoMergeMerging, At: at, Attempt: bson.NewObjectID()}))
	verdict := func(number int, now time.Time) error {
		return d.Settle(&AutoMerge{Repo: "a/b", Number: number, SHA: "old", Outcome: AutoMergeCheckFailed, At: now})
	}
	assert.ErrorIs(t, verdict(1, at), ErrBusy)
	assert.NoError(t, verdict(2, at), "another pull request")
	assert.NoError(t, verdict(1, at.Add(mergeCall)), "the call is over")
}
