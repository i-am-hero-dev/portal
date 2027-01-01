package model

import (
	"strconv"
	"testing"

	"github.com/stretchr/testify/require"
)

// A new case never sends the task back, whatever its severity and whatever the verdict
// says; what breaks something still does.
func TestReviewNormalize_NewCases(t *testing.T) {
	point := func(severity, what string) ReviewPoint {
		p := ReviewPoint{Severity: severity, Where: "a.go:1", What: what, Path: "a.go"}
		if severity != SeverityNit {
			p.Likelihood = LikelyNow
		}
		return p
	}
	// rated is a finding that production sees only sometimes.
	rated := func(severity, what string) ReviewPoint {
		p := point(severity, what)
		p.Likelihood = LikelySometimes
		return p
	}
	rare := func(severity, what string) ReviewPoint {
		p := point(severity, what)
		p.NewCase = true
		return p
	}
	open := rare(SeverityShould, "a late event")
	open.Unfixed = true
	unfixed := point(SeverityShould, "a late event")
	unfixed.Unfixed = true
	late, lateRare := point(SeverityShould, "a late event"), rare(SeverityShould, " A late event")
	list := func(p ...ReviewPoint) []ReviewPoint { return p }
	for name, c := range map[string]struct {
		verdict           string
		points, followUps []ReviewPoint
		want              string
		wantPoints, later []ReviewPoint
		fails             string
	}{
		"only new cases":                {ReviewBack, list(rare(SeverityShould, "a late event"), rare(SeverityNit, "a lost answer")), nil, ReviewOK, nil, list(point(SeverityShould, "a late event"), point(SeverityNit, "a lost answer")), ""},
		"one that is still open":        {ReviewBack, list(open), nil, "", nil, nil, "still open is no new case"},
		"beside a nit":                  {ReviewBack, list(rare(SeverityShould, "a late event"), point(SeverityNit, "a typo")), nil, ReviewOK, list(point(SeverityNit, "a typo")), list(point(SeverityShould, "a late event")), ""},
		"beside a should":               {ReviewBack, list(point(SeverityShould, "the fix is wrong"), rare(SeverityShould, "a late event")), nil, ReviewBack, list(point(SeverityShould, "the fix is wrong")), list(point(SeverityShould, "a late event")), ""},
		"beside a blocker":              {ReviewBack, list(point(SeverityBlocker, "it deletes the file"), rare(SeverityShould, "a late event")), nil, ReviewBack, list(point(SeverityBlocker, "it deletes the file")), list(point(SeverityShould, "a late event")), ""},
		"with an ok":                    {ReviewOK, list(rare(SeverityShould, "a late event")), nil, ReviewOK, nil, list(point(SeverityShould, "a late event")), ""},
		"filed as a follow-up too":      {ReviewBack, list(rated(SeverityShould, "a late event")), list(rated(SeverityShould, " A late event ")), ReviewOK, nil, list(rated(SeverityShould, "A late event")), ""},
		"another finding is filed":      {ReviewBack, list(point(SeverityShould, "a late event 1")), list(point(SeverityShould, "a late event 12")), ReviewBack, list(point(SeverityShould, "a late event 1")), list(point(SeverityShould, "a late event 12")), ""},
		"a blocker as a new case":       {ReviewBack, list(rare(SeverityBlocker, "a rare order")), nil, ReviewOK, nil, list(point(SeverityBlocker, "a rare order")), ""},
		"a blocker that is filed too":   {ReviewBack, list(point(SeverityBlocker, "it deletes the file")), list(point(SeverityShould, "it deletes the file")), "", nil, nil, "point 1: it is still open"},
		"still open and filed too":      {ReviewBack, list(unfixed), list(late), "", nil, nil, "point 1: it is still open"},
		"filed too, open after a nit":   {ReviewBack, list(point(SeverityNit, "a typo"), unfixed), list(late), "", nil, nil, "point 2: it is still open"},
		"new, then still open":          {ReviewBack, list(lateRare, unfixed), nil, "", nil, nil, "with new_case and without it"},
		"still open, then new":          {ReviewBack, list(unfixed, lateRare), nil, "", nil, nil, "with new_case and without it"},
		"new, then to be fixed":         {ReviewBack, list(lateRare, late), nil, "", nil, nil, "with new_case and without it"},
		"to be fixed, then new":         {ReviewBack, list(late, lateRare), nil, "", nil, nil, "with new_case and without it"},
		"new twice":                     {ReviewBack, list(rare(SeverityShould, "a late event"), lateRare), nil, ReviewOK, nil, list(late), ""},
		"new and filed":                 {ReviewBack, list(lateRare), list(late), ReviewOK, nil, list(late), ""},
		"nits alone are still no back":  {ReviewBack, list(point(SeverityNit, "a typo")), nil, "", nil, nil, "nits alone send nothing back"},
		"the mark on a follow-up helps": {ReviewOK, nil, list(rare(SeverityNit, "a late event")), ReviewOK, nil, list(point(SeverityNit, "a late event")), ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := &Review{Verdict: c.verdict, Summary: "read it", Points: c.points, FollowUps: c.followUps}
			err := r.Normalize()
			if c.fails != "" {
				require.ErrorContains(t, err, c.fails)
				return
			}
			for range 2 { // the verdict is checked again before it is stored
				require.NoError(t, err)
				require.Equal(t, c.want, r.Verdict)
				require.ElementsMatch(t, c.wantPoints, r.Points)
				require.Equal(t, c.later, r.FollowUps)
				err = r.Normalize()
			}
		})
	}
}

// As many findings as a review can have are all kept, and the ok waits for nothing.
func TestReviewNormalize_NewCasesAreAllKept(t *testing.T) {
	r := &Review{Verdict: ReviewBack, Summary: "read it", WaitsFor: &HeldReason{Kind: HeldDeploy, Ref: "a1b2c3d4"}}
	for i := range maxReportItems {
		r.Points = append(r.Points, ReviewPoint{Likelihood: "now", Severity: SeverityShould, What: "case " + strconv.Itoa(i), NewCase: true})
		r.FollowUps = append(r.FollowUps, ReviewPoint{Severity: SeverityNit, What: "other " + strconv.Itoa(i)})
	}
	for range 2 {
		require.NoError(t, r.Normalize())
		require.Equal(t, ReviewOK, r.Verdict)
		require.Nil(t, r.WaitsFor)
		require.Empty(t, r.Points)
		require.Len(t, r.FollowUps, 2*maxReportItems)
	}
}

// The reviewer said nothing about the points of the other one, so that back stands.
func TestReview_LeavesBack(t *testing.T) {
	const sha = "a1b2c3d4"
	said := func(author, verdict, at string) *Comment {
		return &Comment{AuthorID: author, Review: &Review{Verdict: verdict, SHA: at}}
	}
	late := said("t#a", ReviewBack, sha)
	late.Review.Late = true
	nobody := said("t#c", ReviewOK, sha)
	nobody.Review.ReviewerUnknown = true
	for name, c := range map[string]struct {
		said []*Comment
		at   string
		want bool
	}{
		"nothing before":                  {nil, sha, false},
		"a back of another":               {[]*Comment{said("t#a", ReviewBack, sha)}, sha, true},
		"an ok that does not count after": {[]*Comment{said("t#a", ReviewBack, sha), nobody}, sha, true},
		"an ok took it away":              {[]*Comment{said("t#a", ReviewBack, sha), said("t#c", ReviewOK, sha)}, sha, false},
		"the reviewer's own back":         {[]*Comment{said("t#b", ReviewBack, sha)}, sha, false},
		"a back of an earlier commit":     {[]*Comment{said("t#a", ReviewBack, "ffff0000")}, sha, false},
		"a back that names no commit":     {[]*Comment{said("t#a", ReviewBack, "")}, sha, true},
		"a back that decided nothing":     {[]*Comment{late}, sha, false},
		"this one names no commit":        {[]*Comment{said("t#a", ReviewBack, sha)}, "", true},
	} {
		r := &Review{Verdict: ReviewBack, Summary: "read it", Points: []ReviewPoint{{Likelihood: "now", Severity: SeverityShould, What: "a late event", NewCase: true}}}
		require.NoError(t, r.Normalize())
		require.Equal(t, c.want, r.LeavesBack(c.said, c.at, "t#b"), name)
		require.Equal(t, !c.want, r.Accepts(), name)
	}
	plain := &Review{Verdict: ReviewOK, Summary: "read it"}
	require.False(t, plain.LeavesBack([]*Comment{said("t#a", ReviewBack, sha)}, sha, "t#b"), "a plain ok judges the whole commit")
}

// The commit is not work of the task: what counts is what the release reads of it.
func TestReview_LeavesBack_SetAside(t *testing.T) {
	const sha = "a1b2c3d4"
	about := func(author, verdict, at string) *Comment {
		return &Comment{AuthorID: author, Review: &Review{Verdict: verdict, About: at, Late: true, Foreign: true}}
	}
	ofTask := &Comment{AuthorID: "t#a", Review: &Review{Verdict: ReviewBack, SHA: "ffff0000"}}
	record := &Comment{AuthorID: "t#a", Review: &Review{Verdict: ReviewBack, Late: true, Foreign: true}}
	for name, c := range map[string]struct {
		said []*Comment
		want bool
	}{
		"nothing before":              {nil, false},
		"a back of another":           {[]*Comment{about("t#a", ReviewBack, sha)}, true},
		"an ok took it away":          {[]*Comment{about("t#a", ReviewBack, sha), about("t#c", ReviewOK, sha)}, false},
		"the reviewer's own back":     {[]*Comment{about("t#b", ReviewBack, sha)}, false},
		"of another commit":           {[]*Comment{about("t#a", ReviewBack, "a1b2c3d5"), ofTask}, false},
		"a record that names nothing": {[]*Comment{record}, false},
	} {
		r := &Review{Verdict: ReviewBack, Summary: "read it", Points: []ReviewPoint{{Likelihood: "now", Severity: SeverityShould, What: "a late event", NewCase: true}}}
		require.NoError(t, r.Normalize())
		r.SetAside()
		require.False(t, r.LeftBack(), name)
		require.Equal(t, c.want, r.LeavesBack(c.said, sha, "t#b"), name)
		require.Equal(t, c.want, r.LeftBack(), name)
	}
}

// The same finding as a point and as a follow-up is one, and the test of either stays.
func TestReviewNormalize_AFiledPointKeepsItsTest(t *testing.T) {
	p := ReviewPoint{Severity: SeverityShould, Where: "a.go:1", What: "a late event"}
	filed := p
	p.Scenario = "@test\nScenario: late\nThen nothing merges"
	r := &Review{Verdict: ReviewOK, Summary: "read it", Points: []ReviewPoint{p}, FollowUps: []ReviewPoint{filed}}
	require.NoError(t, r.Normalize())
	require.Empty(t, r.Points)
	require.Len(t, r.FollowUps, 1)
	require.Equal(t, p.Scenario, r.FollowUps[0].Scenario)
}
