package runnercli

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeCheck runs check@v1 with one verify result (0 = green) and a review
// with back findings to fix; the agent must never run.
func fakeCheck(t *testing.T, verifyErrs, back int, hasPlans bool) (autoState, []string) { //nolint:gocritic // state, calls
	t.Helper()
	var calls []string
	st := autoSteps{
		maxTries: 6, hasPlans: hasPlans,
		agent: func(context.Context, int, string, bool) (int, error) {
			calls = append(calls, "agent")
			return 0, nil
		},
		verify: func(context.Context) (VerifyResult, error) {
			calls = append(calls, "verify")
			return VerifyResult{Pass: verifyErrs == 0, Errors: verifyErrs}, nil
		},
		review: func(context.Context, int) (ReviewResult, error) {
			calls = append(calls, "review")
			res := ReviewResult{}
			for range back {
				res.Back = append(res.Back, ReviewFinding{Severity: sevBlocking, Text: "bug"})
			}
			return res, nil
		},
	}
	p, err := lookupPipeline(checkPipeline)
	require.NoError(t, err)
	s, err := p.Run(context.Background(), st)
	require.NoError(t, err)
	return s, calls
}

func TestCheckPipeline_VerifyThenOneReviewNoAgent(t *testing.T) {
	s, calls := fakeCheck(t, 0, 2, true)
	assert.Equal(t, []string{"verify", "review"}, calls)
	assert.Len(t, s.Open, 2, "findings stay open: there is no agent to fix them")
	assert.Empty(t, s.Why)
}

func TestCheckPipeline_RedVerifyStillReviews(t *testing.T) {
	s, calls := fakeCheck(t, 3, 0, true)
	assert.Equal(t, []string{"verify", "review"}, calls)
	assert.Contains(t, s.Why, "3 error(s)")
}

func TestCheckPipeline_NoPlansReviewsOnly(t *testing.T) {
	_, calls := fakeCheck(t, 0, 0, false)
	assert.Equal(t, []string{"review"}, calls)
}

func TestCheckDiff_PointsAtTheTaskReports(t *testing.T) {
	d := string(checkDiff("HERO-7", []string{"/w/a", "/w/b"}))
	assert.Contains(t, d, `"task_key":"HERO-7","comments":true`)
	assert.Contains(t, d, "git show")
	assert.Contains(t, d, "/w/a, /w/b")
}

func TestCheckPipeline_VerifyErrorStillReviews(t *testing.T) {
	var calls []string
	st := autoSteps{
		hasPlans: true,
		verify: func(context.Context) (VerifyResult, error) {
			calls = append(calls, "verify")
			return VerifyResult{}, errors.New("no image")
		},
		review: func(context.Context, int) (ReviewResult, error) {
			calls = append(calls, "review")
			return ReviewResult{}, nil
		},
	}
	s, err := runCheckV1(context.Background(), st)
	require.NoError(t, err)
	assert.Equal(t, []string{"verify", "review"}, calls)
	assert.Contains(t, s.Why, "no image")
}

func TestCheckVerdict(t *testing.T) {
	back := ReviewResult{Summary: "s", Back: []ReviewFinding{{Severity: sevShouldFix, File: "a.go", Line: 3, Text: "bug", Likelihood: "now", Harm: "security"}}, Nits: []ReviewFinding{{Severity: sevNit, Text: "name"}}}
	rv := checkVerdict(back, "")
	assert.Equal(t, "back", rv.Verdict)
	require.Len(t, rv.Points, 2)
	assert.Equal(t, "should", rv.Points[0].Severity)
	assert.Equal(t, "a.go:3", rv.Points[0].Where)
	assert.Equal(t, "now security", rv.Points[0].Likelihood+" "+rv.Points[0].Harm)
	assert.True(t, rv.Rated)

	ok := checkVerdict(ReviewResult{Nits: back.Nits}, "")
	assert.Equal(t, "ok", ok.Verdict, "nits alone do not send the task back")
	assert.NotEmpty(t, ok.Summary)

	red := checkVerdict(ReviewResult{Summary: "fine"}, "verify on the default branch is red: 2 error(s)")
	assert.Equal(t, "ok", red.Verdict, "a red main is listed, not a verdict")
	assert.Equal(t, "verify on the default branch", red.Points[0].Where)
	assert.Equal(t, "nit now", red.Points[0].Severity+" "+red.Points[0].Likelihood, "the hub refuses an ok with more")
}
