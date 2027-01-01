package model

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// A later verdict that was stored with its shoulds moved to the follow-ups is posted again
// from storage, where nothing says that they were moved.
func TestReview_ALaterRoundHoldsItsMovedFindings(t *testing.T) {
	stored := func(round int) *Review {
		r := &Review{Verdict: ReviewOK, Summary: "read it", Round: round}
		for i := range maxReportItems + 1 {
			r.FollowUps = append(r.FollowUps, ReviewPoint{Severity: SeverityNit, What: "finding " + strconv.Itoa(i)})
		}
		return r
	}
	require.NoError(t, stored(BlockerFromRound).Normalize())
	require.ErrorContains(t, stored(1).Normalize(), "follow_ups")
}
