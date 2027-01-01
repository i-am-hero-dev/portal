package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator/model"
	taskmodel "iamhero.dev/internal/task/model"
)

const stuckLost = "DEMO-2 lost its review, which ended without a verdict ('attach keeper: context deadline exceeded')"

// loseReview stores that a review of DEMO-2 ended without a verdict now.
func (s *ticker) loseReview() {
	s.happen(model.Event{Kind: model.EventNoVerdict, TaskKey: "DEMO-2", Detail: "attach keeper: context deadline exceeded", Status: taskmodel.StatusReview})
}

// A review whose session did not start leaves its task without a reviewer: the next run
// is told, each time.
func TestWake_AReviewEndedWithoutAVerdict(t *testing.T) {
	s := newWakes(t)
	s.skip += time.Minute
	s.loseReview()
	s.next()
	require.Len(t, s.texts, 2)
	assert.Contains(t, s.woke(), stuckLost)
	s.end(false)
	s.skip += 5 * time.Minute
	s.wake()
	require.Len(t, s.texts, 3, "that run was lost")
	assert.Contains(t, s.woke(), stuckLost)
	s.end(true)
	s.next()
	require.Len(t, s.texts, 3, "once for each end")

	s.loseReview()
	s.next()
	require.Len(t, s.texts, 4, "the second review ended the same way")
}

// lostReviews has the heartbeat name DEMO-2, then loses reviews of it, each of which
// starts a run; after them the heartbeat names the task once more.
func lostReviews(t *testing.T, n int) {
	s := newWakes(t)
	s.stuck = []model.Event{stuckUnreviewed("DEMO-2", s.now().Add(-3*time.Hour))}
	const nobody = "DEMO-2 is in review and nobody reviews it"
	s.beat()
	require.Len(t, s.texts, 2)
	require.Contains(t, s.woke(), nobody)
	s.finishTold(about(model.EventUnreviewed, "DEMO-2"))
	s.beat()
	require.Len(t, s.texts, 2, "told of it already")

	for i := range n {
		s.skip += time.Minute
		s.loseReview()
		s.stuck[0].At = s.now()
		s.next()
		require.Len(t, s.texts, 3+i)
		require.Contains(t, s.woke(), "lost its review")
		s.finishTold(about(model.EventNoVerdict, "DEMO-2")) // and it did not start another one
	}

	s.beat()
	require.Len(t, s.texts, 3+n)
	assert.Contains(t, s.woke(), nobody)
	s.finishTold(about(model.EventUnreviewed, "DEMO-2"))
	s.beat()
	require.Len(t, s.texts, 3+n, "nothing new since")
}

// The heartbeat told a run of the task before its review was lost, so that is no reason
// to be silent about it now.
func TestWake_TheHeartbeatNamesATaskAgainAfterALostReview(t *testing.T) { lostReviews(t, 1) }
