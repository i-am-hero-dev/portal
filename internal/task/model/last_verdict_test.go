package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLastVerdict(t *testing.T) {
	report := func(sha string) *Comment {
		return &Comment{Report: &Report{State: ReportReadyForReview, Commits: []CommitRef{{SHA: sha}}}}
	}
	ok := func(sha string) *Comment { return &Comment{Review: &Review{Verdict: ReviewOK, SHA: sha}} }
	back := &Comment{Review: &Review{Verdict: ReviewBack}}
	unknown := &Comment{Review: &Review{Verdict: ReviewOK, ReviewerUnknown: true}}
	for name, tc := range map[string]struct {
		comments     []*Comment
		verdict, sha string
		unreviewed   bool
	}{
		"nothing":                   {nil, "", "", false},
		"handed over":               {[]*Comment{report("aaaaaaa")}, "", "", false},
		"an ok that does not count": {[]*Comment{report("aaaaaaa"), unknown}, "", "", false},
		"ok":                        {[]*Comment{report("aaaaaaa"), ok("")}, ReviewOK, "aaaaaaa", false},
		"reported again":            {[]*Comment{report("aaaaaaa"), ok("aaaaaaaa"), report("aaaaaaa")}, ReviewOK, "aaaaaaaa", false},
		"newer work after the ok":   {[]*Comment{report("aaaaaaa"), ok(""), report("bbbbbbb")}, ReviewOK, "aaaaaaa", true},
		"ok of an earlier round":    {[]*Comment{report("aaaaaaa"), report("bbbbbbb"), ok("aaaaaaa")}, ReviewOK, "aaaaaaa", true},
		"back":                      {[]*Comment{report("aaaaaaa"), back}, ReviewBack, "aaaaaaa", false},
		"late back after the ok":    {[]*Comment{report("aaaaaaa"), ok("aaaaaaa"), {Review: &Review{Verdict: ReviewBack, Late: true}}}, ReviewOK, "aaaaaaa", false},
		"fixed after the back":      {[]*Comment{report("aaaaaaa"), back, report("bbbbbbb")}, ReviewBack, "aaaaaaa", true},
		"handed over without a fix": {[]*Comment{report("aaaaaaa"), back, report("aaaaaaa")}, ReviewBack, "aaaaaaa", true},
		"fixed, then an unknown ok": {[]*Comment{report("aaaaaaa"), back, report("bbbbbbb"), unknown}, ReviewBack, "aaaaaaa", true},
		"fixed and reviewed":        {[]*Comment{report("aaaaaaa"), back, report("bbbbbbb"), ok("bbbbbbb")}, ReviewOK, "bbbbbbb", false},
	} {
		t.Run(name, func(t *testing.T) {
			last, sha, unreviewed := LastVerdict(tc.comments)
			verdict := ""
			if last != nil {
				verdict = last.Review.Verdict
			}
			assert.Equal(t, tc.verdict, verdict)
			assert.Equal(t, tc.sha, sha)
			assert.Equal(t, tc.unreviewed, unreviewed)
		})
	}
}

// A back that takes an ok on another commit back leaves the last verdict as it is.
func TestLastVerdict_AnOKIsTakenBack(t *testing.T) {
	first, second := "1111111", "2222222"
	takesBack := &Comment{Review: &Review{Verdict: ReviewBack, TakesBack: first}}
	last, sha, _ := LastVerdict([]*Comment{verdict(ReviewOK, first), verdict(ReviewOK, second), takesBack})
	require.Equal(t, ReviewOK, last.Review.Verdict)
	require.Equal(t, second, sha)
	last, sha, _ = LastVerdict([]*Comment{verdict(ReviewOK, first), reported(second), takesBack})
	require.Equal(t, ReviewBack, last.Review.Verdict)
	require.Equal(t, first, sha, "not the commit that was reported last")
}
