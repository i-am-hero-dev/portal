package prtasks

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery/model"
)

// runs starts the workflow with head a and returns the heads that were read.
func runs(t *testing.T, answer func(in Input) bool, event func(env *testsuite.TestWorkflowEnvironment)) (heads []string, err error) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivityWithOptions(func(_ context.Context, in Input) (Result, error) { //nolint:gocritic // like the real one
		heads = append(heads, in.PR.HeadSHA)
		if answer(in) {
			return Result{Behind: true}, nil
		}
		return Result{Read: in.revision()}, nil
	}, activity.RegisterOptions{Name: ActivityName})
	if event != nil {
		event(env)
	}
	env.ExecuteWorkflow(Workflow, Input{PR: model.PR{Number: 7, HeadSHA: "a"}})
	require.True(t, env.IsWorkflowCompleted())
	return heads, env.GetWorkflowError()
}

func TestWorkflow(t *testing.T) {
	later := func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow(readSignal, Input{PR: model.PR{Number: 7, HeadSHA: "b"}}) }, time.Second)
	}
	heads, err := runs(t, func(Input) bool { return false }, nil)
	require.NoError(t, err)
	assert.Equal(t, []string{"a"}, heads)

	heads, err = runs(t, func(in Input) bool { return in.PR.HeadSHA == "a" }, later)
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b"}, heads, "an event that comes meanwhile is read at once")

	heads, err = runs(t, func(Input) bool { return true }, nil)
	require.ErrorContains(t, err, "do not have its head")
	assert.Len(t, heads, len(pauses)+1)
	var last []bool
	_, _ = runs(t, func(in Input) bool { last = append(last, in.Last); return true }, nil)
	assert.Equal(t, []bool{false, false, false, false, true}, last)
}
