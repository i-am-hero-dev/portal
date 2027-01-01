package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestReview_Normalize(t *testing.T) {
	ok := &Review{Verdict: ReviewOK, Summary: "  fine  "}
	require.NoError(t, ok.Normalize())
	require.Equal(t, "fine", ok.Summary)

	back := &Review{Verdict: ReviewBack, Summary: "x", Points: []ReviewPoint{{Likelihood: "now", Severity: SeverityBlocker, Where: "a", What: "b", Fix: "c"}}, NotChecked: []string{" iPhone ", ""}}
	require.NoError(t, back.Normalize())
	require.Equal(t, []string{"iPhone"}, back.NotChecked)
	require.Contains(t, back.Markdown(), "1. [blocker] a: b → c")
	require.Contains(t, back.Markdown(), "Not checked:\n- iPhone")
	require.Equal(t, "**review: ok** — good\n", (&Review{Verdict: ReviewOK, Summary: "good"}).Markdown())
	require.Equal(t, "**review: ok** (does not count: reviewer not known) — good\n", (&Review{Verdict: ReviewOK, Summary: "good", ReviewerUnknown: true}).Markdown())
	require.Equal(t, "**review: ok** (does not count: it stands beside another verdict) — good\n", (&Review{Verdict: ReviewOK, Summary: "good", Late: true}).Markdown())
	require.Equal(t, "**review: ok** (does not count: its commit is not the work under review) — good\n", (&Review{Verdict: ReviewOK, Summary: "good", Late: true, Foreign: true}).Markdown())

	for name, r := range map[string]*Review{
		"verdict":        {Verdict: "maybe", Summary: "x"},
		"summary":        {Verdict: ReviewOK},
		"back no points": {Verdict: ReviewBack, Summary: "x"},
		"severity":       {Verdict: ReviewOK, Summary: "x", Points: []ReviewPoint{{Severity: "major", What: "y"}}},
		"no what":        {Verdict: ReviewOK, Summary: "x", Points: []ReviewPoint{{Severity: SeverityNit}}},
	} {
		require.Error(t, r.Normalize(), name)
	}
}

// What must be fixed cannot stand beside an ok; a smaller finding can.
func TestReviewNormalize_AnOKWithoutWhatMustBeFixed(t *testing.T) {
	for name, tc := range map[string]struct {
		verdict string
		point   ReviewPoint
		refused bool
	}{
		"ok with a blocker":           {ReviewOK, ReviewPoint{Likelihood: "now", Severity: SeverityBlocker, What: "it deletes the file"}, true},
		"ok with a point still open":  {ReviewOK, ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: "no test", Unfixed: true}, true},
		"ok with a should prod hits":  {ReviewOK, ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: "no test"}, true},
		"ok with a rare should":       {ReviewOK, ReviewPoint{Likelihood: "sometimes", Severity: SeverityShould, What: "no test"}, false},
		"ok with a nit":               {ReviewOK, ReviewPoint{Severity: SeverityNit, What: "a typo"}, false},
		"ok with a nit still open":    {ReviewOK, ReviewPoint{Severity: SeverityNit, What: "a typo", Unfixed: true}, false},
		"back with a blocker":         {ReviewBack, ReviewPoint{Likelihood: "now", Severity: SeverityBlocker, What: "it deletes the file"}, false},
		"back with a point left open": {ReviewBack, ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: "no test", Unfixed: true}, false},
	} {
		// Behind a small one: every point is looked at.
		r := &Review{Verdict: tc.verdict, Summary: "x", Points: []ReviewPoint{{Severity: SeverityNit, What: "y"}, tc.point}}
		err := r.Normalize()
		if !tc.refused {
			require.NoError(t, err, name)
			continue
		}
		require.ErrorContains(t, err, "point 2: an ok cannot have a point that sends the task back", name)
	}
}

// A nit holds nothing, however many there are and whether an earlier back named it: such
// a back is refused, and the ok that its error asks for is taken.
func TestReviewNormalize_ABackNeedsMoreThanNits(t *testing.T) {
	nit := ReviewPoint{Severity: " nit ", What: "a typo"}
	open := nit
	open.Unfixed = true
	for name, points := range map[string][]ReviewPoint{"one": {nit}, "three": {nit, nit, nit}, "still open": {open, nit}} {
		clone := func() []ReviewPoint { return append([]ReviewPoint(nil), points...) }
		back := &Review{Verdict: ReviewBack, Summary: "x", Points: clone(), FollowUps: []ReviewPoint{{Likelihood: "now", Severity: SeverityShould, What: "later"}}}
		require.ErrorContains(t, back.Normalize(), "a back needs a blocker or should point", name)
		require.NoError(t, (&Review{Verdict: ReviewOK, Summary: "x", Points: clone()}).Normalize(), name)
		require.NoError(t, (&Review{Verdict: ReviewOK, Summary: "x", FollowUps: clone()}).Normalize(), name)
	}
	should := &Review{Verdict: ReviewBack, Summary: "x", Points: []ReviewPoint{nit, {Likelihood: "now", Severity: SeverityShould, What: "no test"}}}
	require.NoError(t, should.Normalize())
}
