package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestStandsBeside(t *testing.T) {
	const sha, other = "a1b2c3d4", "ffff0000"
	should, nit := ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: "no test"}, ReviewPoint{Severity: SeverityNit, What: "a typo"}
	open := should
	open.Unfixed = true
	said := func(verdict, at string) *Comment {
		return &Comment{AuthorID: "t#codex-1", Review: &Review{Verdict: verdict, SHA: at}}
	}
	unknown := said(ReviewOK, sha)
	unknown.Review.ReviewerUnknown = true
	for name, tc := range map[string]struct {
		said   []*Comment
		points []ReviewPoint
		again  string
		author string
		want   bool
	}{
		"small points after an ok":             {said: []*Comment{said(ReviewOK, sha)}, points: []ReviewPoint{should, nit}, want: true},
		"a blocker":                            {said: []*Comment{said(ReviewOK, sha)}, points: []ReviewPoint{nit, {Likelihood: "now", Severity: SeverityBlocker, What: "it loses data"}}},
		"a point that was still open":          {said: []*Comment{said(ReviewOK, sha)}, points: []ReviewPoint{open}},
		"a nit that was still open":            {said: []*Comment{said(ReviewOK, sha)}, points: []ReviewPoint{should, {Severity: SeverityNit, What: "a typo", Unfixed: true}}, want: true},
		"no ok yet":                            {points: []ReviewPoint{should}},
		"the ok is on another commit":          {said: []*Comment{said(ReviewOK, other)}, points: []ReviewPoint{should}},
		"the ok was taken away since":          {said: []*Comment{said(ReviewOK, sha), said(ReviewBack, sha)}, points: []ReviewPoint{should}},
		"a back without a commit ended the ok": {said: []*Comment{said(ReviewOK, sha), said(ReviewBack, "")}, points: []ReviewPoint{should}},
		"nobody knows who gave the ok":         {said: []*Comment{unknown}, points: []ReviewPoint{should}},
		"it was asked for with a reason":       {said: []*Comment{said(ReviewOK, sha)}, points: []ReviewPoint{should}, again: "measure it"},
		"the reviewer's own ok":                {said: []*Comment{said(ReviewOK, sha)}, points: []ReviewPoint{should}, author: "t#codex-1"},
	} {
		t.Run(name, func(t *testing.T) {
			r := &Review{Verdict: ReviewBack, Summary: "read it", Points: tc.points, Again: tc.again}
			assert.NoError(t, r.Normalize(), "only such a back gets here")
			assert.Equal(t, tc.want, r.StandsBeside(tc.said, sha, tc.author))
			if !tc.want {
				assert.Equal(t, ReviewBack, r.Verdict)
				assert.Equal(t, tc.points, r.Points)
				return
			}
			assert.Equal(t, tc.points, r.FollowUps)
			assert.Empty(t, r.Points)
			assert.False(t, r.Accepts(), "the ok before it is the one that counts")
			assert.NoError(t, r.Normalize())
		})
	}
}

// Two full lists fit a verdict each, and all of them are kept.
func TestStandsBeside_KeepsEveryFinding(t *testing.T) {
	full := func(what string) []ReviewPoint {
		out := make([]ReviewPoint, maxReportItems)
		for i := range out {
			out[i] = ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: what}
		}
		return out
	}
	r := &Review{Verdict: ReviewBack, Summary: "read it", Points: full("a point"), FollowUps: full("a later one")}
	assert.True(t, r.StandsBeside([]*Comment{{AuthorID: "t#codex-1", Review: &Review{Verdict: ReviewOK, SHA: "a1b2c3d4"}}}, "a1b2c3d4", ""))
	assert.Len(t, r.FollowUps, 2*maxReportItems)
	assert.NoError(t, r.Normalize())

	plain := &Review{Verdict: ReviewBack, Summary: "read it", Points: full("a point"), FollowUps: append(full("a later one"), ReviewPoint{Severity: SeverityNit, What: "one more"})}
	assert.ErrorContains(t, plain.Normalize(), "at most 20 follow_ups")
}
