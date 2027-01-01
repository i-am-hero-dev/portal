// Package temporaltest makes the Temporal environment for workflow tests.
package temporaltest

import (
	"time"

	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/worker"
)

// Limit is how long a workflow under test may hold its turn, and how long a
// test may wait with nothing happening. Both count real time and are 1 s and
// 3 s in the SDK: on a busy machine a workflow that only waits for a CPU then
// fails with "Potential deadlock detected". A passing test never waits for it.
const Limit = time.Minute

// NewEnv returns a workflow test environment for a busy machine. A test that
// calls SetWorkerOptions itself has to set DeadlockDetectionTimeout to Limit,
// because that call replaces all options.
func NewEnv() *testsuite.TestWorkflowEnvironment {
	env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
	env.SetWorkerOptions(worker.Options{DeadlockDetectionTimeout: Limit})
	env.SetTestTimeout(Limit)
	return env
}
