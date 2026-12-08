package workflows

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

// registerStaleActivityStub registers a stub activity for the stale detection
// activity name so the test workflow environment recognizes it.
func registerStaleActivityStub(env *testsuite.TestWorkflowEnvironment) {
	env.RegisterActivityWithOptions(
		func() (int, error) { return 0, nil },
		activity.RegisterOptions{Name: DetectStaleAllProjectsActivityName},
	)
}

// TestStaleDetectionWorkflow_Success verifies that the workflow dispatches
// the DetectStaleAllProjects activity and completes successfully.
func TestStaleDetectionWorkflow_Success(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerStaleActivityStub(env)

	env.OnActivity(DetectStaleAllProjectsActivityName, mock.Anything).Return(5, nil)

	wf := &StaleDetectionWorkflow{}
	env.ExecuteWorkflow(wf.Execute)

	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
}

// TestStaleDetectionWorkflow_ZeroStale verifies that the workflow completes
// even when no stale tasks are found.
func TestStaleDetectionWorkflow_ZeroStale(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerStaleActivityStub(env)

	env.OnActivity(DetectStaleAllProjectsActivityName, mock.Anything).Return(0, nil)

	wf := &StaleDetectionWorkflow{}
	env.ExecuteWorkflow(wf.Execute)

	require.True(t, env.IsWorkflowCompleted())
	require.NoError(t, env.GetWorkflowError())
}

// TestStaleDetectionWorkflow_ActivityError verifies that the workflow propagates
// activity errors correctly.
func TestStaleDetectionWorkflow_ActivityError(t *testing.T) {
	s := testsuite.WorkflowTestSuite{}
	env := s.NewTestWorkflowEnvironment()
	registerStaleActivityStub(env)

	env.OnActivity(DetectStaleAllProjectsActivityName, mock.Anything).Return(0, assert.AnError)

	wf := &StaleDetectionWorkflow{}
	env.ExecuteWorkflow(wf.Execute)

	require.True(t, env.IsWorkflowCompleted())
	require.Error(t, env.GetWorkflowError())
}
