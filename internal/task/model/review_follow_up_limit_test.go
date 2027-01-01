package model

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func shoulds(n int) []ReviewPoint {
	out := make([]ReviewPoint, n)
	for i := range out {
		out[i] = ReviewPoint{Severity: SeverityShould, Where: "a.go", What: fmt.Sprintf("finding %d", i), Likelihood: LikelyNow}
	}
	return out
}

// What the first pass accepts has to pass again when the verdict is posted.
func TestReview_FollowUpsAfterRoutingHaveALimit(t *testing.T) {
	all := shoulds(2*maxReportItems + 1)
	over := &Review{Verdict: ReviewOK, Summary: "read it", Round: BlockerFromRound,
		FollowUps: all[:2*maxReportItems], Points: all[2*maxReportItems:]}
	require.ErrorContains(t, over.Normalize(), "at most 40 follow_ups")

	all = shoulds(maxReportItems + 1)
	all[maxReportItems].NewCase = true
	first := &Review{Verdict: ReviewOK, Summary: "read it", Round: 1, FollowUps: all[:maxReportItems], Points: all[maxReportItems:]}
	require.NoError(t, first.Normalize())
	raw, err := bson.Marshal(first)
	require.NoError(t, err)
	var stored Review
	require.NoError(t, bson.Unmarshal(raw, &stored))
	require.NoError(t, stored.Normalize())
	assert.Len(t, stored.FollowUps, maxReportItems+1)
}

// A rare copy of a point that stays is not filed too: the second pass would refuse the pair.
func TestReview_ARareCopyOfAPointThatStays(t *testing.T) {
	now := shoulds(1)[0]
	rare := now
	rare.Likelihood = LikelyTheoretical
	r := &Review{Verdict: ReviewBack, Summary: "read it", Round: 1, Points: []ReviewPoint{now, rare}}
	require.NoError(t, r.Normalize())
	require.NoError(t, r.Normalize())
	assert.Len(t, r.Points, 1)
	assert.Empty(t, r.FollowUps)
}
