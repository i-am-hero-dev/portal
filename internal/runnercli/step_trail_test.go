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
