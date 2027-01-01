package runnercli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeAuto runs the graph with an agent that always exits 0 and a verify
// that returns the given error counts in turn (0 = green).
func fakeAuto(t *testing.T, counts []int, maxTries int, hasPlans bool) (autoState, []string) { //nolint:gocritic // state, feedback per try
	t.Helper()
	var feedback []string
	i := 0
	st := autoSteps{
		maxTries: maxTries, hasPlans: hasPlans,
		agent: func(_ context.Context, _ int, fb string, _ bool) (int, error) {
			feedback = append(feedback, fb)
			return 0, nil
		},
		verify: func(_ context.Context) (VerifyResult, error) {
			n := counts[i]
			i++
			return VerifyResult{Pass: n == 0, Errors: n, Report: "boom"}, nil
		},
	}
	// Through the registry: every graph test below runs auto@v1 as a run does.
	p, err := lookupPipeline(autoPipeline)
	require.NoError(t, err)
	s, err := p.Run(context.Background(), st)
	require.NoError(t, err)
	return s, feedback
}

func TestAutoGraph_GreenFirstTry(t *testing.T) {
	s, fb := fakeAuto(t, []int{0}, 6, true)
	assert.True(t, s.Green)
	assert.Equal(t, 1, s.Tries)
	assert.Equal(t, []string{""}, fb)
}

// S3: red verify gives the agent the output and another try.
func TestAutoGraph_RedThenGreen(t *testing.T) {
	s, fb := fakeAuto(t, []int{4, 0}, 6, true)
	assert.True(t, s.Green)
	assert.Equal(t, 2, s.Tries)
	assert.Equal(t, []string{"", "boom"}, fb)
}

// S6: 9 → 5 → 3 → 3 → 3 stops after two flat results.
func TestAutoGraph_StallStops(t *testing.T) {
	s, _ := fakeAuto(t, []int{9, 5, 3, 3, 3}, 6, true)
	assert.False(t, s.Green)
	assert.Equal(t, 5, s.Tries)
	assert.Contains(t, s.Why, "stopped improving")
}

func TestAutoGraph_CapStops(t *testing.T) {
	s, _ := fakeAuto(t, []int{9, 8, 7}, 3, true)
	assert.False(t, s.Green)
	assert.Equal(t, 3, s.Tries)
	assert.Contains(t, s.Why, "limit")
}

func TestAutoGraph_NoPlansSkipsVerify(t *testing.T) {
	s, _ := fakeAuto(t, nil, 6, false)
	assert.Equal(t, 1, s.Tries)
	assert.False(t, s.Green)
	assert.Empty(t, s.Why)
}
