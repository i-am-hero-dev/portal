package model

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
)

// What a full comment leaves out is counted whenever the note about it fits.
func TestCommentMarkdown_CountsOmittedWork(t *testing.T) {
	const one = "1 more finding is on the review card.\n"
	const all = "20 more findings are on the review card.\n"
	work := ReviewPoint{Severity: SeverityShould, What: strings.Repeat("x", 499)}
	mixed := []ReviewPoint{work}
	for range 19 {
		mixed = append(mixed, ReviewPoint{Severity: SeverityNit, What: strings.Repeat("y", 499)})
	}
	// every nit whole, and the shortest previews of them that are still shown
	full := 19 * len("- [nit] "+strings.Repeat("y", 499)+"\n")
	shortest := len("See the review card for all 19 nits in full.\n") + 19*len("- [nit] ..")
	for _, tc := range []struct {
		name   string
		points []ReviewPoint
		room   int
		want   string
	}{
		{"nits shown, should left out", mixed, 2000, one},
		{"whole nits and exactly the note", mixed, full + len(one), one},
		{"one short of whole nits", mixed, full + len(one) - 1, one},
		{"shortest previews and exactly the note", mixed, shortest + len(one), one},
		{"one short of any preview", mixed, shortest + len(one) - 1, all},
		{"exact room for the should alone", []ReviewPoint{work}, len(one), one},
		{"one short for the should alone", []ReviewPoint{work}, len(one) - 1, ""},
		{"exact room, nits left out too", mixed, len(all), all},
		{"one short, nits left out too", mixed, len(all) - 1, ""},
	} {
		for _, key := range []string{"", "DEMO-2"} {
			t.Run(tc.name+" "+key, func(t *testing.T) {
				r := Review{Verdict: ReviewOK, FollowUps: tc.points, FollowUpTask: key}
				fixed := utf8.RuneCountInString(r.markdown(""))
				r.Summary = strings.Repeat("s", MaxCommentBodyLength-fixed-tc.room)
				body := r.CommentMarkdown()
				require.LessOrEqual(t, utf8.RuneCountInString(body), MaxCommentBodyLength)
				require.NotContains(t, body, "[should]")
				if tc.want == "" {
					require.NotContains(t, body, "on the review card.\n")
					return
				}
				require.Contains(t, body, tc.want)
			})
		}
	}
}

func TestReviewMixedLimit(t *testing.T) {
	r := Review{Verdict: ReviewOK, FollowUpTask: "DEMO-1"}
	for _, key := range []string{"DEMO-1", "DEMO-2", "DEMO-3"} {
		r.FollowUps = append(r.FollowUps, ReviewPoint{Severity: SeverityShould, What: strings.Repeat("Є", 490), Destination: key})
	}
	r.FollowUps = append(r.FollowUps, ReviewPoint{Severity: SeverityNit, What: "tiny"}, ReviewPoint{Severity: SeverityShould, What: "still waiting"})
	r.Summary = strings.Repeat("я", MaxCommentBodyLength-700)
	body := r.CommentMarkdown()
	require.LessOrEqual(t, utf8.RuneCountInString(body), MaxCommentBodyLength)
	for _, s := range []string{"DEMO-1", "DEMO-2", "DEMO-3", "tiny", "still waiting"} {
		require.Contains(t, body, s)
	}
}
