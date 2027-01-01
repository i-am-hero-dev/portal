package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestBackWaits(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	later, past := now.Add(time.Hour), now
	verdict := func(v string, w *HeldReason) *Comment {
		return &Comment{ID: bson.NewObjectID(), Type: CommentReview, Review: &Review{Verdict: v, WaitsFor: w}}
	}
	waits := verdict(ReviewBack, &HeldReason{Kind: HeldWindow, Text: "a day of log", Until: &later})
	handOver := &Comment{ID: bson.NewObjectID(), Type: CommentReport, Report: &Report{State: ReportReadyForReview}}

	got := (&Task{}).BackWaits([]*Comment{waits}, now)
	require.NotNil(t, got)
	assert.Equal(t, waits.ID.Hex(), got.Ref)
	assert.Empty(t, waits.Review.WaitsFor.Ref, "the stored verdict stays as it is")
	deploy := (&Task{}).BackWaits([]*Comment{verdict(ReviewBack, &HeldReason{Kind: HeldDeploy, Ref: "a1b2c3d4"})}, now)
	require.NotNil(t, deploy)
	assert.Equal(t, "a1b2c3d4", deploy.Ref)

	for name, comments := range map[string][]*Comment{
		"no verdict":              nil,
		"a back without it":       {verdict(ReviewBack, nil)},
		"its time is over":        {verdict(ReviewBack, &HeldReason{Kind: HeldWindow, Text: "x", Until: &past})},
		"a later back without it": {waits, verdict(ReviewBack, nil)},
		"a later ok":              {waits, verdict(ReviewOK, nil)},
		"handed over again":       {waits, handOver},
	} {
		assert.Nil(t, (&Task{}).BackWaits(comments, now), name)
	}
}

func TestBackWaits_HandedOverWithoutAReport(t *testing.T) {
	now := time.Date(2026, 12, 29, 9, 0, 0, 0, time.UTC)
	until := now.Add(time.Hour)
	said := []*Comment{{ID: bson.NewObjectID(), CreatedAt: now, Review: &Review{Verdict: ReviewBack, WaitsFor: &HeldReason{Kind: HeldWindow, Text: "x", Until: &until}}}}
	move := func(from, to string, at time.Duration) StatusChange {
		return StatusChange{From: from, To: to, ChangedAt: now.Add(at)}
	}
	sent := &Task{Status: StatusInProgress, StatusHistory: []StatusChange{move(StatusInProgress, StatusReview, -time.Hour), move(StatusReview, StatusInProgress, time.Second)}}
	assert.NotNil(t, sent.BackWaits(said, now))
	sent.StatusHistory = append(sent.StatusHistory, move(StatusInProgress, StatusReview, time.Minute), move(StatusReview, StatusInProgress, 2*time.Minute))
	assert.Nil(t, sent.BackWaits(said, now), "taken back from review later: the old back asks for nothing")
}

func TestStandsBeside_WaitsForNothing(t *testing.T) {
	sha := "a1b2c3d4e5f6a7b8c9d0a1b2c3d4e5f6a7b8c9d0"
	said := []*Comment{{AuthorID: "alice", Review: &Review{Verdict: ReviewOK, SHA: sha}}}
	r := &Review{Verdict: ReviewBack, Summary: "s", Points: []ReviewPoint{{Likelihood: "now", Severity: SeverityShould, What: "w"}}, WaitsFor: &HeldReason{Kind: HeldDeploy, Ref: sha}}
	require.True(t, r.StandsBeside(said, sha, "bob"))
	assert.NoError(t, r.Normalize())
}

func TestReview_WaitsFor(t *testing.T) {
	until := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		verdict string
		waits   HeldReason
		want    string
	}{
		"a deploy":           {ReviewBack, HeldReason{Kind: HeldDeploy, Ref: "a1b2c3d"}, ""},
		"a window":           {ReviewBack, HeldReason{Kind: HeldWindow, Text: "a day of log", Until: &until}, ""},
		"with an ok":         {ReviewOK, HeldReason{Kind: HeldDeploy, Ref: "a1b2c3d"}, "only with the verdict back"},
		"a commit too short": {ReviewBack, HeldReason{Kind: HeldDeploy, Ref: "a1b2c3"}, "needs ref"},
		"no end":             {ReviewBack, HeldReason{Kind: HeldWindow, Text: "a day of log"}, "needs text"},
		"no text":            {ReviewBack, HeldReason{Kind: HeldWindow, Until: &until}, "needs text"},
		"another kind":       {ReviewBack, HeldReason{Kind: HeldOther, Text: "a part"}, "must be deploy or prod_window"},
	} {
		r := &Review{Verdict: tc.verdict, Summary: "s", Points: []ReviewPoint{{Likelihood: "now", Severity: SeverityBlocker, What: "w"}}, WaitsFor: &tc.waits}
		err := r.Normalize()
		if tc.want == "" {
			assert.NoError(t, err, name)
			continue
		}
		assert.ErrorContains(t, err, tc.want, name)
	}
}
