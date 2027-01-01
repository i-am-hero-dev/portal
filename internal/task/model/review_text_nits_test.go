package model

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// The comment has a size limit. The card and a retry still need the complete list.
func TestShorten_KeepsNits(t *testing.T) {
	nit := ReviewPoint{Severity: SeverityNit, What: "last typo"}
	work := ReviewPoint{Severity: SeverityShould, Where: "a_very_long_file_name.go", What: strings.Repeat("я", 500)}
	r := Review{Verdict: ReviewOK, Summary: "read", FollowUpTask: "DEMO-2"}
	for range 19 {
		r.FollowUps = append(r.FollowUps, work)
	}
	r.FollowUps = append(r.FollowUps, nit)
	require.NoError(t, r.Normalize())
	body := r.Markdown()
	require.LessOrEqual(t, utf8.RuneCountInString(body), MaxCommentBodyLength)
	require.Contains(t, body, "last typo")
	require.Contains(t, body, "DEMO-2")
	require.Contains(t, body, "review card")
	require.Contains(t, body, "[should]")
	require.Len(t, r.FollowUps, 20)
	require.Len(t, r.ToFile(0), 19)
	require.Empty(t, r.ToFile(19))
}

func TestCommentMarkdown_Pending(t *testing.T) {
	for _, tc := range []struct {
		name, severity string
		points         int
	}{
		{"work", "", 0},
		{"nits", SeverityNit, 5},
		{"blocker", SeverityBlocker, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Review{Verdict: ReviewOK, Summary: "summary", Checked: []string{"checked item"},
				NotChecked: []string{"pending check"}, Answers: []ScenarioResult{{ID: "S1", Evidence: "evidence"}}}
			if tc.severity == SeverityBlocker {
				r.Verdict = ReviewBack
			}
			for range tc.points {
				r.Points = append(r.Points, ReviewPoint{Severity: tc.severity, What: strings.Repeat("я", 499)})
			}
			for range 20 - tc.points {
				r.FollowUps = append(r.FollowUps, ReviewPoint{Severity: SeverityShould, What: strings.Repeat("x", 499)})
			}
			r.Unfiled = r.FollowUps
			body := r.CommentMarkdown()
			for _, s := range []string{"summary", "checked item", "pending check", "evidence", "review card"} {
				require.Contains(t, body, s)
			}
			require.Equal(t, tc.points, strings.Count(body, strings.Repeat("я", 499)))
			require.GreaterOrEqual(t, strings.Count(body, "[should]"), 18-tc.points)
			require.LessOrEqual(t, utf8.RuneCountInString(body), MaxCommentBodyLength)
		})
	}
}
