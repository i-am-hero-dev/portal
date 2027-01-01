package release

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func unknown(v Verdict) Verdict {
	v.Unknown = true
	return v
}

// An ok of a reviewer that iamhero does not know neither lets a commit ship nor
// undoes what a known one said; a refusal holds whoever gave it.
func TestJudge_UnknownReviewer(t *testing.T) {
	const says = "does not know which session gave it"
	unbound := unknown(Verdict{TaskKey: "DEMO-A", OK: true, At: at(1)})
	for name, c := range map[string]struct {
		verdicts  []Verdict
		candidate string
		why       Reason
		detail    string
	}{
		"ok":                  {[]Verdict{unknown(verdict("a", true, 1))}, "", ReasonNoReview, says},
		"ok without a commit": {[]Verdict{unbound}, "", ReasonNoReview, "the ok of DEMO-A names no commit"},
		"after a known ok":    {[]Verdict{verdict("a", true, 1), unknown(verdict("a", true, 2))}, "a", "", ""},
		"before a known ok":   {[]Verdict{unknown(verdict("a", true, 1)), verdict("a", true, 2)}, "a", "", ""},
		"after a back":        {[]Verdict{verdict("a", false, 1), unknown(verdict("a", true, 2))}, "", ReasonBack, says},
		"a back":              {[]Verdict{verdict("a", true, 1), unknown(verdict("a", false, 2))}, "", ReasonBack, ""},
	} {
		t.Run(name, func(t *testing.T) {
			a := Judge(facts(line("a"), c.verdicts...))
			if c.candidate != "" {
				want(t, a, c.candidate, "", "")
				return
			}
			assert.Nil(t, a.Candidate)
			require.NotNil(t, a.Blocked)
			assert.Equal(t, c.why, a.Blocked.Reason)
			assert.Contains(t, a.Blocked.Detail, c.detail)
		})
	}
}

func TestNotClosable_UnknownReviewer(t *testing.T) {
	f := closable()
	f.Verdicts = []Verdict{{SHA: "bbbbbbb", OK: true, Unknown: true, At: at(3)}}
	why := NotClosable(f)
	require.Len(t, why, 1)
	assert.Contains(t, why[0], "nobody reviewed it")
	assert.Contains(t, why[0], "does not know which session gave it")

	f.Verdicts = append(f.Verdicts, Verdict{SHA: "bbbbbbb", OK: true, At: at(2)})
	assert.Empty(t, NotClosable(f), "the known ok before it stands")
}
