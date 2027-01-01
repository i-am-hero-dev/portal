package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Three commits of one task. A verdict about one commit alone counts there and at no
// other: it accepts nothing below, answers no back of the task, and holds nothing else.
func TestJudge_AVerdictAboutOneCommitAlone(t *testing.T) {
	about := func(letter string, ok bool, minute int) Verdict {
		v := verdict(letter, ok, minute)
		v.TaskKey, v.CommitOnly = "DEMO-1", true
		return v
	}
	of := func(letter string, ok bool, minute int) Verdict {
		v := about(letter, ok, minute)
		v.CommitOnly = false
		return v
	}
	for name, tc := range map[string]struct {
		verdicts []Verdict
		want     map[string]string // the reason that holds each commit, "" = none
	}{
		"an ok":                      {[]Verdict{about("c", true, 1)}, map[string]string{"a": string(ReasonNoReview), "b": string(ReasonNoReview), "c": ""}},
		"an ok after a back":         {[]Verdict{of("a", false, 1), about("c", true, 2)}, map[string]string{"a": string(ReasonBack), "b": string(ReasonBack), "c": ""}},
		"a back":                     {[]Verdict{of("c", true, 1), about("b", false, 2)}, map[string]string{"a": "", "b": string(ReasonBack), "c": ""}},
		"a back, then the task's ok": {[]Verdict{about("b", false, 1), of("c", true, 2)}, map[string]string{"a": "", "b": "", "c": ""}},
		"each has its own":           {[]Verdict{about("a", true, 1), about("b", true, 2), about("c", true, 3)}, map[string]string{"a": "", "b": "", "c": ""}},
	} {
		t.Run(name, func(t *testing.T) {
			l := line("abc")
			for i := range l.Commits {
				l.Commits[i].Keys = []string{"DEMO-1"}
			}
			r := newReviews(&Facts{Line: l, Verdicts: tc.verdicts})
			got := map[string]string{}
			for i, letter := range []string{"a", "b", "c"} {
				got[letter] = ""
				if b := r.block(i, 2); b != nil {
					got[letter] = string(b.Reason)
				}
			}
			assert.Equal(t, tc.want, got)
		})
	}
}
