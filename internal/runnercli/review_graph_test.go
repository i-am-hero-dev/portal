package runnercli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// call is one step the fake review pipeline saw.
type call struct {
	node       string
	fromReview bool
}

// fakeReview runs review@v1 with an agent that exits 0, verify results in
// turn (0 = green) and review rounds in turn (number of findings to fix).
func fakeReview(t *testing.T, verify, reviews []int, hasPlans bool) (autoState, []call) { //nolint:gocritic // state, calls
	t.Helper()
	var calls []call
	vi, ri := 0, 0
	st := autoSteps{
		maxTries: 6, hasPlans: hasPlans,
		agent: func(_ context.Context, _ int, _ string, fromReview bool) (int, error) {
			calls = append(calls, call{"agent", fromReview})
			return 0, nil
		},
		verify: func(_ context.Context) (VerifyResult, error) {
			calls = append(calls, call{node: "verify"})
			n := verify[vi]
			vi++
			return VerifyResult{Pass: n == 0, Errors: n, Report: "boom"}, nil
		},
		review: func(_ context.Context, _ int) (ReviewResult, error) {
			calls = append(calls, call{node: "review"})
			n := reviews[ri]
			ri++
			res := ReviewResult{Nits: []ReviewFinding{{Severity: sevNit, Text: "name"}}}
			for range n {
				res.Back = append(res.Back, ReviewFinding{Severity: sevBlocking, Text: "bug"})
			}
			return res, nil
		},
	}
	p, err := lookupPipeline(reviewPipeline)
	require.NoError(t, err)
	s, err := p.Run(context.Background(), st)
	require.NoError(t, err)
	return s, calls
}

func nodes(cs []call) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.node
	}
	return out
}

func TestReviewGraph_CleanReviewEnds(t *testing.T) {
	s, calls := fakeReview(t, []int{0}, []int{0}, true)
	assert.Equal(t, []string{"agent", "verify", "review"}, nodes(calls))
	assert.Empty(t, s.Open)
	assert.Equal(t, 0, s.Exit)
}

// Findings go back to the agent's own session, then verify and review again.
func TestReviewGraph_FindingsGoBackThenClean(t *testing.T) {
	s, calls := fakeReview(t, []int{0, 0}, []int{2, 0}, true)
	assert.Equal(t, []string{"agent", "verify", "review", "agent", "verify", "review"}, nodes(calls))
	assert.True(t, calls[3].fromReview, "the second agent try fixes review findings")
	assert.Empty(t, s.Open)
}

// After two rounds the run ends with the findings still open (hand-over).
func TestReviewGraph_TwoRoundsThenHandOverWithOpenFindings(t *testing.T) {
	s, calls := fakeReview(t, []int{0, 0}, []int{1, 3}, true)
	assert.Equal(t, 2, s.Reviews)
	assert.Len(t, s.Open, 3)
	assert.Equal(t, []string{"agent", "verify", "review", "agent", "verify", "review"}, nodes(calls))
	assert.Empty(t, s.Why, "open findings do not make the run red")
}

// Review comes only after a green verify; a red one loops as in auto@v1.
func TestReviewGraph_RedVerifyBeforeReview(t *testing.T) {
	_, calls := fakeReview(t, []int{4, 0}, []int{0}, true)
	assert.Equal(t, []string{"agent", "verify", "agent", "verify", "review"}, nodes(calls))
	assert.False(t, calls[2].fromReview)
}

// Nothing to verify: agent → review.
func TestReviewGraph_NoPlans(t *testing.T) {
	_, calls := fakeReview(t, nil, []int{0}, false)
	assert.Equal(t, []string{"agent", "review"}, nodes(calls))
}

func TestParseReview(t *testing.T) {
	res, err := parseReview([]byte(`{"summary":"ok","findings":[{"severity":"Blocking","likelihood":"now","file":"a.go","line":3,"text":"bug"},{"severity":"nit","likelihood":"now","text":"name"},{"severity":"should-fix","likelihood":"now","text":"test"}]}`))
	require.NoError(t, err)
	assert.Len(t, res.Back, 2)
	assert.Len(t, res.Nits, 1)
	for _, bad := range []string{`nope`, `{"findings":[{"severity":"major","likelihood":"now","text":"x"}]}`, `{"findings":[{"severity":"nit","likelihood":"now"}]}`} {
		_, err := parseReview([]byte(bad))
		assert.Error(t, err, bad)
	}
	fb := reviewFeedback(res.Back)
	assert.Contains(t, fb, "**blocking** `a.go:3`: bug")
	rep := reviewReport(reviewPipeline, []ReviewResult{res}, res.Back)
	assert.Contains(t, rep, "Still open after 1 rounds")
}

func TestReviewSession_ArgsAndBudget(t *testing.T) {
	a := &AgentRun{Review: "review it"}
	assert.Equal(t, "2", a.budget(), "20% of the agent cap")
	assert.Equal(t, "review it", a.Prompt())
	args := a.reviewArgs()
	require.Len(t, args, 2)
	assert.Contains(t, args[1], "Write")
	assert.Contains(t, args[1], "mcp__iamhero__comment_task")
	assert.Nil(t, (&AgentRun{}).reviewArgs())
	assert.Equal(t, agentBudgetUSD, (&AgentRun{}).budget())
}
