package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/testsuite"

	"iamhero.dev/internal/epicqa/service"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

// looks answers the looks at an epic one after the other; the last answer stays.
type looks struct {
	answers []any // a state or an error
	persons []string
	at      []time.Duration
	during  func(n int)
}

func (l *looks) run(t *testing.T, on bool, steps func(env *testsuite.TestWorkflowEnvironment)) *testsuite.TestWorkflowEnvironment {
	t.Helper()
	env := temporaltest.NewEnv()
	from := env.Now()
	Register(env, &Activity{On: on, Look: func(ctx context.Context, _ bson.ObjectID, person string) (string, error) {
		assert.Equal(t, "acme", tenant.Get(ctx))
		l.persons, l.at = append(l.persons, person), append(l.at, env.Now().Sub(from))
		n := len(l.persons)
		if l.during != nil {
			l.during(n)
		}
		if err, failed := l.answers[min(n, len(l.answers))-1].(error); failed {
			return "", err
		}
		return l.answers[min(n, len(l.answers))-1].(string), nil
	}}, &Sweep{}, &Filing{})
	if steps != nil {
		steps(env)
	}
	env.ExecuteWorkflow(WorkflowName, input("alice"))
	require.True(t, env.IsWorkflowCompleted())
	return env
}

func input(person string) Input {
	return Input{TenantID: "acme", EpicID: "65a000000000000000000001", Person: person}
}

func TestWorkflow_FollowsTheWalkToItsEnd(t *testing.T) {
	l := &looks{answers: []any{service.LookWalking, service.LookWalking, service.LookOver}}
	require.NoError(t, l.run(t, true, nil).GetWorkflowError())
	require.Len(t, l.at, 3)
	assert.GreaterOrEqual(t, l.at[2], 2*walkEvery)
	assert.Less(t, l.at[2], laterEvery)
}

func TestWorkflow_WaitsForTheBudget(t *testing.T) {
	l := &looks{answers: []any{service.LookLater, service.LookLater, service.LookOver}}
	require.NoError(t, l.run(t, true, nil).GetWorkflowError())
	require.Len(t, l.at, 3)
	assert.GreaterOrEqual(t, l.at[2], 2*laterEvery)
}

func TestWorkflow_ASignalDuringALook(t *testing.T) {
	l := &looks{answers: []any{service.LookOver}}
	require.NoError(t, l.run(t, true, func(env *testsuite.TestWorkflowEnvironment) {
		l.during = func(n int) {
			if n == 1 {
				env.SignalWorkflow(lookSignal, input("bob"))
			}
		}
	}).GetWorkflowError())
	assert.Equal(t, []string{"alice", "bob"}, l.persons)
}

// The sweep and an event of GitHub name nobody: who closed the last subtask stays.
func TestWorkflow_ASignalOfNobody(t *testing.T) {
	l := &looks{answers: []any{service.LookLater, service.LookOver}}
	require.NoError(t, l.run(t, true, func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow(lookSignal, input("")) }, time.Minute)
	}).GetWorkflowError())
	assert.Equal(t, []string{"alice", "alice"}, l.persons)
}

func TestWorkflow_ASignalEndsTheWait(t *testing.T) {
	l := &looks{answers: []any{service.LookLater, service.LookOver}}
	require.NoError(t, l.run(t, true, func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { env.SignalWorkflow(lookSignal, input("alice")) }, time.Minute)
	}).GetWorkflowError())
	require.Len(t, l.at, 2)
	assert.Less(t, l.at[1], laterEvery)
}

// A round may be walking, so a failure that lasts does not end the looks.
func TestWorkflow_AFailureThatLasts(t *testing.T) {
	away := errors.New("the database is away")
	l := &looks{}
	for range 15 { // more than the tries of one activity
		l.answers = append(l.answers, away)
	}
	l.answers = append(l.answers, service.LookOver)
	require.NoError(t, l.run(t, true, nil).GetWorkflowError())
	assert.Len(t, l.at, 16)
}

func TestWorkflow_NothingToLookAt(t *testing.T) {
	off := &looks{}
	require.NoError(t, off.run(t, false, nil).GetWorkflowError())
	assert.Empty(t, off.at, "switched off since")

	gone := &looks{answers: []any{errx.NotFound("task not found")}}
	require.NoError(t, gone.run(t, true, nil).GetWorkflowError())
	assert.Len(t, gone.at, 1, "the epic was deleted")

	env := temporaltest.NewEnv()
	Register(env, &Activity{On: true}, &Sweep{}, &Filing{})
	env.ExecuteWorkflow(WorkflowName, Input{TenantID: "acme", EpicID: "DEMO-1", Person: "alice"})
	require.ErrorContains(t, env.GetWorkflowError(), "bad input")
}
