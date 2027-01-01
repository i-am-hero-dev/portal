package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestStepTrail_TriesAndStatuses(t *testing.T) {
	var tr stepTrail
	tr.begin("agent")
	tr.end(true, agentResult(0))
	tr.begin("verify")
	tr.end(false, verifyResult(VerifyResult{Errors: 5}))
	tr.begin("agent")
	got := tr.list()
	require.Len(t, got, 3)
	assert.Equal(t, 2, got[2].Try)
	assert.Equal(t, model.StepRunning, got[2].Status)
	assert.Equal(t, "5 error(s)", got[1].Result)
	assert.True(t, model.ValidSteps(got))

	tr.closeOpen("stopped")
	got = tr.list()
	assert.Equal(t, model.StepFailed, got[2].Status)
	assert.NotNil(t, got[2].EndedAt)
	tr.closeOpen("again") // a closed pass stays as it was
	assert.Equal(t, "stopped", tr.list()[2].Result)
}

func TestStepTrail_NilIsSafe(t *testing.T) {
	var tr *stepTrail
	tr.begin("agent")
	tr.end(true, "")
	assert.Nil(t, tr.list())
}

func TestStepTrail_CostGoesOnTheRunningStep(t *testing.T) {
	var tr stepTrail
	tr.addCost(9, nil) // no step yet: dropped
	tr.begin("agent")
	tr.addCost(1.5, nil)
	tr.addCost(0.5, nil) // a second session of the same step adds up
	before := tr.list()
	tr.addCost(0, nil) // nothing reported: no change
	tr.end(true, agentResult(0))
	tr.begin("verify")
	tr.end(true, "")
	got := tr.list()
	require.NotNil(t, got[0].CostUSD)
	assert.InDelta(t, 2.0, *got[0].CostUSD, 1e-9)
	assert.Nil(t, got[1].CostUSD)
	assert.InDelta(t, 2.0, *before[0].CostUSD, 1e-9, "an earlier copy is not changed later")
	assert.True(t, model.ValidSteps(got))
}
