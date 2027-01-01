package prtasks

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/delivery/model"
)

func ask(head string, callback bool) Input {
	return Input{PR: model.PR{Number: 7, HeadSHA: head, BaseSHA: "base", State: "open"}, Callback: callback}
}

type sent struct {
	at time.Duration
	in Input
}

// follow runs the workflow asked for head b. The try numbered n, from 1, takes a minute and
// answers answer(n); no head at all is a list that stays behind.
func follow(t *testing.T, answer func(n int) (string, error), signals ...sent) (reads int, err error) {
	t.Helper()
	var suite testsuite.WorkflowTestSuite
	env := suite.NewTestWorkflowEnvironment()
	env.RegisterActivityWithOptions(func(context.Context, Input) (Result, error) { return Result{}, nil },
		activity.RegisterOptions{Name: ActivityName})
	env.OnActivity(ActivityName, mock.Anything, mock.Anything).Return(func(context.Context, Input) (Result, error) {
		reads++
		head, failed := answer(reads)
		if failed != nil {
			return Result{}, temporal.NewNonRetryableApplicationError(failed.Error(), "Failed", failed)
		}
		if head == "" {
			return Result{Behind: true}, nil
		}
		return Result{Read: revision(head, "", "base", "open")}, nil
	}).After(time.Minute)
	for _, s := range signals {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow(readSignal, s.in) }, s.at)
	}
	env.ExecuteWorkflow(Workflow, ask("b", false))
	require.True(t, env.IsWorkflowCompleted())
	return reads, env.GetWorkflowError()
}

func TestWorkflow_AStaleReadIsTriedAgain(t *testing.T) {
	reads, err := follow(t, func(n int) (string, error) {
		if n < 3 {
			return "a", nil
		}
		return "b", nil
	})
	require.NoError(t, err)
	assert.Equal(t, 3, reads, "until GitHub shows what was asked")

	reads, err = follow(t, func(int) (string, error) { return "a", nil })
	require.NoError(t, err)
	assert.Equal(t, len(pauses)+1, reads, "not for ever")
}

const (
	duringFirst = time.Second
	inThePause  = time.Minute + time.Second
)

func always(head string) func(int) (string, error) {
	return func(int) (string, error) { return head, nil }
}

func TestWorkflow_AnEventOfWhatWasComparedSettlesTheAsk(t *testing.T) {
	for name, s := range map[string]sent{
		"a label during the read":  {duringFirst, ask("c", true)},
		"a push during the read":   {duringFirst, ask("c", false)},
		"a label during the pause": {inThePause, ask("c", true)},
		"a push during the pause":  {inThePause, ask("c", false)},
	} {
		reads, err := follow(t, always("c"), s)
		require.NoError(t, err, name)
		assert.Equal(t, 1, reads, name)
	}
}

// A request from a record names no base commit: it has the pull request read, and the
// ask of the event is not answered by that.
func TestWorkflow_ARequestFromARecordKeepsThePendingAsk(t *testing.T) {
	record := ask("b", false)
	record.PR.BaseSHA = ""
	reads, err := follow(t, func(n int) (string, error) {
		if n < 3 {
			return "a", nil
		}
		return "b", nil
	}, sent{inThePause, record})
	require.NoError(t, err)
	assert.Equal(t, 3, reads)
}

func TestWorkflow_ACallbackDuringTheLastTryIsNotLost(t *testing.T) {
	failed := func(n int) (string, error) {
		if n == 1 {
			return "", errors.New("GitHub does not answer")
		}
		return "b", nil
	}
	reads, err := follow(t, failed, sent{duringFirst, ask("b", true)})
	require.NoError(t, err)
	assert.Equal(t, 2, reads)

	reads, err = follow(t, failed)
	require.Error(t, err)
	assert.Equal(t, 1, reads)

	// The last try starts after the four before it and their pauses.
	duringLast := 4*time.Minute + 12*time.Minute + 35*time.Second + time.Second
	for name, head := range map[string]string{"another revision": "a", "a list behind": ""} {
		reads, _ = follow(t, always(head), sent{duringLast, ask("b", true)})
		assert.Equal(t, 2*(len(pauses)+1), reads, name+": one more round")
	}
}

// b was asked. GitHub shows a during the first read, during which two signals come, and
// what the case says after it.
func TestWorkflow_TheLastEventSaysWhereGitHubIs(t *testing.T) {
	record := ask("b", false)
	record.PR.BaseSHA = ""
	later := duringFirst + time.Second
	for name, c := range map[string]struct {
		first, then Input
		after       string
		reads       int
	}{
		"a then b":        {ask("a", true), ask("b", true), "b", 2},
		"b then a":        {ask("b", true), ask("a", true), "b", 1},
		"a then a record": {ask("a", true), record, "a", 2},
		"a record then a": {record, ask("a", true), "a", 2},
		"c then a":        {ask("c", false), ask("a", true), "a", 2},
	} {
		reads, err := follow(t, func(n int) (string, error) {
			if n == 1 {
				return "a", nil
			}
			return c.after, nil
		}, sent{duringFirst, c.first}, sent{later, c.then})
		require.NoError(t, err, name)
		assert.Equal(t, c.reads, reads, name)
	}
}
