package model

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Another build cannot be put right, whatever else the result says; a walk that did not
// happen is about no build.
func TestAccept_AnotherBuild(t *testing.T) {
	other := strings.Repeat("b", 40)
	for name, res := range map[string]*Result{
		"complete":   {Commit: other, Walked: result().Walked},
		"no role":    {Commit: other},
		"upper case": {Commit: " " + strings.ToUpper(other) + " ", Findings: []Finding{{Kind: "bug"}}},
	} {
		end, err := round().Accept(res)
		require.NoError(t, err, name)
		assert.Equal(t, &End{State: StateStale, Built: other, Reason: "the app was built at " + other + " and the round is about " + sha}, end, name)
	}
	end, err := round().Accept(&Result{Commit: other, NotRun: "no app"})
	require.NoError(t, err)
	assert.Equal(t, StateNotRun, end.State)
	same := result()
	same.Commit = strings.ToUpper(sha)
	end, err = round().Accept(same)
	require.NoError(t, err)
	assert.Equal(t, StatePassed, end.State)
}

func TestAccept_AGapAsks(t *testing.T) {
	longest := strings.Repeat("ї", maxShort)
	for name, c := range map[string]struct{ kind, question, proposal, want string }{
		"no question":           {KindGap, "", "By name.", "question needs 1 to 300"},
		"a blank question":      {KindGap, " \n", "By name.", "question needs 1 to 300"},
		"no proposal":           {KindGap, "Which order?", "", "proposal needs 1 to 300"},
		"a blank proposal":      {KindGap, "Which order?", "\t", "proposal needs 1 to 300"},
		"a long question":       {KindGap, longest + "?", "By name.", "question needs 1 to 300"},
		"a long proposal":       {KindGap, "Which order?", longest + ".", "proposal needs 1 to 300"},
		"one character":         {KindGap, "?", "-", ""},
		"at the limit":          {KindGap, " " + longest + " ", longest + " ", ""},
		"defect with one":       {KindDefect, "Which order?", "", "question: only a gap"},
		"defect with an answer": {KindDefect, "", "By name.", "proposal: only a gap"},
		"idea with an answer":   {KindBeyond, "", "By name.", "proposal: only a gap"},
		"noise with a question": {KindNoise, "Which order?", "", "question: only a gap"},
		"defect without":        {KindDefect, "", "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			f := finding(c.kind, "S1", "sort-order")
			f.Question, f.Proposal = c.question, c.proposal
			end, err := round().Accept(result(f))
			if c.want != "" {
				require.ErrorContains(t, err, c.want)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, strings.TrimSpace(c.question), end.Findings[0].Question)
			assert.Equal(t, strings.TrimSpace(c.proposal), end.Findings[0].Proposal)
			assert.Equal(t, "DEMO-1/"+c.kind+"/S1/sort-order", end.Findings[0].Key, "the texts are not in the key")
		})
	}
}

func TestBrief_AGapAsks(t *testing.T) {
	r := round()
	for _, want := range []string{"one question is one decision", "accepting it is the whole answer", "At most 300 characters"} {
		assert.Contains(t, r.Brief(), want)
	}
	assert.NotContains(t, r.Brief(), "%!")
	r.After = 1
	assert.NotContains(t, r.Brief(), "proposal", "a later round takes no new gap")
}
