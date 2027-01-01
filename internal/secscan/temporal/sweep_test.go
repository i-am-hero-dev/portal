package temporal

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"
)

// The findings that wait get their tasks when no scan is due and when starting the due
// ones fails; that failure is still the sweep's.
func TestSweep_FilesTasksWhateverTheDueScansDo(t *testing.T) {
	for _, due := range []error{nil, errors.New("the database is away")} {
		env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
		filed := 0
		env.RegisterActivityWithOptions(func(context.Context) error { return due }, activity.RegisterOptions{Name: startDueActivity})
		env.RegisterActivityWithOptions(func(context.Context) error { filed++; return nil }, activity.RegisterOptions{Name: fileTasksActivity})
		env.RegisterActivityWithOptions(func(context.Context) error { return nil }, activity.RegisterOptions{Name: holdActivity})
		env.ExecuteWorkflow(Sweep)
		require.True(t, env.IsWorkflowCompleted())
		assert.Equal(t, due != nil, env.GetWorkflowError() != nil)
		assert.Equal(t, 1, filed)
	}
}

// A failure of one part of the sweep does not stop the other two.
func TestSweep_ThePartsDoNotStopEachOther(t *testing.T) {
	for _, broken := range []string{startDueActivity, fileTasksActivity, holdActivity} {
		env := (&testsuite.WorkflowTestSuite{}).NewTestWorkflowEnvironment()
		ran := map[string]bool{}
		for _, name := range []string{startDueActivity, fileTasksActivity, holdActivity} {
			env.RegisterActivityWithOptions(func(context.Context) error {
				ran[name] = true
				if name == broken {
					return errors.New("away")
				}
				return nil
			}, activity.RegisterOptions{Name: name})
		}
		env.ExecuteWorkflow(Sweep)
		require.True(t, env.IsWorkflowCompleted())
		require.Error(t, env.GetWorkflowError(), broken)
		assert.Len(t, ran, 3, broken)
	}
}
