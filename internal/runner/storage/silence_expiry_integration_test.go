//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/temporal"
)

// One check stops the turn as silent, then finds its keeper gone: the reason names both.
func TestCheck_SilenceAndKeeperExpiryInOneCheck(t *testing.T) {
	const lost = "its computer went away"
	w := newTurn(t)
	silent := w.start.Add(-model.OrchestratorSilence - time.Minute)
	w.set(bson.D{
		{Key: "leasedAt", Value: silent},
		{Key: "orchestrator.tick.at", Value: silent},
		{Key: "orchestrator.tick.takenAt", Value: silent},
		{Key: "lastBeatAt", Value: w.start.Add(-model.ReadoptionTimeout - time.Second)},
	})

	var s testsuite.WorkflowTestSuite
	env := s.NewTestActivityEnvironment()
	a := temporal.NewActivities(w.runs, nil)
	env.RegisterActivity(a.Check)
	val, err := env.ExecuteActivity(a.Check, temporal.Input{TenantID: "t", RunID: w.id.Hex()})
	require.NoError(t, err)
	var res temporal.CheckResult
	require.NoError(t, val.Get(&res))
	require.True(t, res.Over)

	r := w.get()
	assert.Equal(t, model.RunFailed, r.State)
	assert.False(t, r.Live)
	assert.Equal(t, model.OrchestratorSilent+"; "+lost, r.Reason)
	assert.Equal(t, int64(2), r.LeaseEpoch, "the keeper was expired on the way")
}
