package temporal_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"

	demotemporal "iamhero.dev/internal/demo/temporal"
)

type fakeResetter struct {
	calls   int
	failFor int // fail this many first calls
}

func (f *fakeResetter) Reset(context.Context) error {
	f.calls++
	if f.calls <= f.failFor {
		return errors.New("mongo is restarting")
	}
	return nil
}

func run(t *testing.T, r *fakeResetter) error {
	t.Helper()
	env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
	demotemporal.Register(env, r)
	env.ExecuteWorkflow(demotemporal.WorkflowName)
	require.True(t, env.IsWorkflowCompleted())
	return env.GetWorkflowError()
}

func TestResetWorkflow_RunsTheResetOnce(t *testing.T) {
	r := &fakeResetter{}
	require.NoError(t, run(t, r))
	assert.Equal(t, 1, r.calls)
}

// A failing reset is retried until it works: a dirty demo must not wait for
// the next hour.
func TestResetWorkflow_RetriesAFailingReset(t *testing.T) {
	r := &fakeResetter{failFor: 3}
	require.NoError(t, run(t, r))
	assert.Equal(t, 4, r.calls)
}

func TestResetWorkflow_GivesUpAfterTheRetriesAreSpent(t *testing.T) {
	r := &fakeResetter{failFor: 100}
	require.Error(t, run(t, r))
	assert.Equal(t, 8, r.calls, "eight attempts, then the workflow fails and shows in Temporal")
}
