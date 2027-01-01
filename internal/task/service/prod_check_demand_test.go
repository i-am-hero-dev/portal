package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

// Checks that are asked for start only for a task that has a production scenario.
func TestRunProdChecks_OnDemand(t *testing.T) {
	w := newPullWorld(t, taskmodel.StatusInProgress)
	_, err := w.svc.RunProdChecks(agentCtx(), w.task.ID.Hex())
	require.ErrorContains(t, err, "no @prod scenario")
	assert.Zero(t, w.checks.n)

	w.withProd()
	run, err := w.svc.RunProdChecks(agentCtx(), w.task.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, "run", run)
	assert.Equal(t, 1, w.checks.n)
}
