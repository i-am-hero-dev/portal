package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only what prod hits now, a should in the first review alone, and what is hard sends a
// task back; every other point is a follow-up next to an ok.
func TestReviewNormalize_ByLikelihood(t *testing.T) {
	point := func(severity, likely, harm, what string) ReviewPoint {
		return ReviewPoint{Severity: severity, Where: "a.go:1", What: what, Likelihood: likely, Harm: harm}
	}
	for name, tc := range map[string]struct {
		point ReviewPoint
		round int
		want  string // the verdict after Normalize
	}{
		"a theoretical should is a follow-up":     {point(SeverityShould, LikelyTheoretical, "", "Unmet: an edit between two reads"), 1, ReviewOK},
		"a theoretical blocker is a follow-up":    {point(SeverityBlocker, LikelyTheoretical, "", "Unmet: a rare order"), 1, ReviewOK},
		"a should that prod hits now is a back":   {point(SeverityShould, LikelyNow, "", "Unmet: every save fails"), 1, ReviewBack},
		"a theoretical data loss is a back":       {point(SeverityShould, LikelyTheoretical, HarmDataLoss, "Unmet: an answer is dropped"), 1, ReviewBack},
		"a sometimes should is a follow-up":       {point(SeverityShould, LikelySometimes, "", "Unmet: a retry runs twice"), 1, ReviewOK},
		"a third-round sometimes should":          {point(SeverityShould, LikelySometimes, "", "Unmet: a retry runs twice"), 3, ReviewOK},
		"a third-round should that prod hits now": {point(SeverityShould, LikelyNow, "", "Unmet: every save fails"), 3, ReviewOK},
		"a third-round regression is a back":      {point(SeverityShould, LikelySometimes, "", "Regression: the list is empty"), 3, ReviewBack},
		"a third-round security hole is a back":   {point(SeverityBlocker, LikelyTheoretical, HarmSecurity, "Unmet: a token in the log"), 3, ReviewBack},
		"the second back still counts now":        {point(SeverityBlocker, LikelyNow, "", "Unmet: every save fails"), 2, ReviewBack},
	} {
		t.Run(name, func(t *testing.T) {
			r := &Review{Verdict: ReviewBack, Summary: "read it", Points: []ReviewPoint{tc.point}, Round: tc.round}
			require.NoError(t, r.Normalize())
			assert.Equal(t, tc.want, r.Verdict)
			if tc.want == ReviewOK {
				assert.Empty(t, r.Points)
				require.Len(t, r.FollowUps, 1)
				assert.Equal(t, tc.point.What, r.FollowUps[0].What)
			}
		})
	}
}

// Every point needs a likelihood, a nit too, and a harm that is not known is refused.
func TestReviewNormalize_ALikelihoodIsRequired(t *testing.T) {
	for name, p := range map[string]ReviewPoint{
		"none":           {Severity: SeverityShould, What: "x"},
		"a nit":          {Severity: SeverityNit, What: "x"},
		"unknown":        {Severity: SeverityBlocker, What: "x", Likelihood: "often"},
		"unknown harm":   {Severity: SeverityBlocker, What: "x", Likelihood: LikelyNow, Harm: "outage"},
		"in a follow-up": {Severity: SeverityShould, What: "x"},
	} {
		r := &Review{Verdict: ReviewBack, Summary: "x", Points: []ReviewPoint{p}}
		if name == "in a follow-up" {
			r = &Review{Verdict: ReviewOK, Summary: "x", FollowUps: []ReviewPoint{p}}
		}
		err := r.RequireLikelihood()
		if err == nil {
			err = r.Normalize()
		}
		require.Error(t, err, name)
		assert.Regexp(t, "likelihood|harm must be", err.Error(), name)
	}
	old := &Review{Verdict: ReviewBack, Summary: "x", Points: []ReviewPoint{{Severity: SeverityShould, What: "no test"}}}
	require.NoError(t, old.Normalize(), "a stored verdict or a checker of an older runner has none")
	assert.Equal(t, ReviewBack, old.Verdict, "and keeps the rule from before: a should of a back sends it back")
}

// A hard finding called a nit is still hard: an ok with it is refused.
func TestReviewNormalize_AHardNit(t *testing.T) {
	for name, p := range map[string]ReviewPoint{
		"harm":       {Severity: SeverityNit, What: "a lost answer", Likelihood: LikelyTheoretical, Harm: HarmDataLoss},
		"regression": {Severity: SeverityNit, What: "Regression: the list is empty", Likelihood: LikelySometimes},
	} {
		err := (&Review{Verdict: ReviewOK, Summary: "x", Points: []ReviewPoint{p}}).Normalize()
		assert.ErrorContains(t, err, "an ok cannot have a point that sends the task back", name)
	}
}

// A should that is still open sends the task back only in the first review and when
// production hits it now; else it is a follow-up, and posting it in follow_ups is taken.
func TestReviewNormalize_AnOpenPoint(t *testing.T) {
	open := func(likely string) []ReviewPoint {
		return []ReviewPoint{{Severity: SeverityShould, What: "no test", Likelihood: likely, Unfixed: true}}
	}
	for name, c := range map[string]struct {
		likely string
		round  int
		want   string
	}{
		"rare in the second back":  {LikelySometimes, 2, ReviewOK},
		"now in the second back":   {LikelyNow, 2, ReviewOK},
		"now in the first back":    {LikelyNow, 1, ReviewBack},
		"now in the third back":    {LikelyNow, 3, ReviewOK},
		"theoretical in the first": {LikelyTheoretical, 1, ReviewOK},
	} {
		r := &Review{Verdict: ReviewBack, Summary: "x", Points: open(c.likely), Round: c.round}
		require.NoError(t, r.Normalize(), name)
		assert.Equal(t, c.want, r.Verdict, name)
	}
	filed := &Review{Verdict: ReviewOK, Summary: "x", FollowUps: open(LikelySometimes), Round: 2}
	require.NoError(t, filed.Normalize(), "a rare open point may be posted as a follow-up")
	nowFiled := &Review{Verdict: ReviewOK, Summary: "x", FollowUps: open(LikelyNow), Round: 1}
	assert.ErrorContains(t, nowFiled.Normalize(), "never a follow-up")
}

// A point without a likelihood comes from a checker of a runner or a record stored
// before: it keeps the rule from before, but a late should is a follow-up.
func TestReviewNormalize_UnratedKeepsTheRuleFromBefore(t *testing.T) {
	should := ReviewPoint{Severity: SeverityShould, What: "the default branch is red"}
	ok := &Review{Verdict: ReviewOK, Summary: "x", Points: []ReviewPoint{should}, Round: 5}
	require.NoError(t, ok.Normalize(), "a should beside an ok, as a red verify")
	assert.Equal(t, ReviewOK, ok.Verdict)
	back := &Review{Verdict: ReviewBack, Summary: "x", Points: []ReviewPoint{should}, Round: 2}
	require.NoError(t, back.Normalize())
	assert.Equal(t, ReviewOK, back.Verdict, "but from the second review on a should is a follow-up")
	open := &Review{Verdict: ReviewOK, Summary: "x", Points: []ReviewPoint{{Severity: SeverityShould, What: "no test", Unfixed: true}}}
	assert.ErrorContains(t, open.Normalize(), "an ok cannot have")
}
