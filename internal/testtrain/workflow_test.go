package testtrain_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/testsuite"
	"go.temporal.io/sdk/workflow"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/testtrain"
	"iamhero.dev/pkg/temporaltest"
)

func follow(t *testing.T, s *scene, steps func(env *testsuite.TestWorkflowEnvironment)) (time.Duration, error) {
	t.Helper()
	env := temporaltest.NewEnv()
	s.looker().Register(env)
	steps(env)
	from := env.Now()
	env.ExecuteWorkflow(testtrain.WorkflowName, testtrain.Input{TenantID: "acme", ID: s.train.ID.Hex()})
	require.True(t, env.IsWorkflowCompleted())
	return env.Now().Sub(from), env.GetWorkflowError()
}

// passes is a look that finds both jobs passed.
func (s *scene) passes() {
	js := []testtrain.Job{s.job(browser, testtrain.Passed), s.job(integration, testtrain.Passed)}
	s.reads(s.plan(), js...)
	s.hears(js...)
	s.readsPlan(s.plan(js...))
}

// always answers every look alike, until until is called.
func (s *scene) always(p *testtrain.Plan, js ...testtrain.Job) (until func()) {
	task, tr := s.task, p.Trains[0]
	calls := []*mock.Call{
		s.trains.EXPECT().Train(mock.Anything, "acme", s.train.ID).Return(&tr, p, nil).Call,
		s.jobs.EXPECT().Silent(mock.Anything, mock.Anything, mock.Anything).Return(nil).Call,
		s.jobs.EXPECT().Of(mock.Anything, "acme", shop, shaA).Return(js, nil).Call,
		s.tasks.EXPECT().Get(mock.Anything, taskID).Return(&task, nil).Call,
	}
	return func() {
		for _, c := range calls {
			c.Unset()
		}
	}
}

func TestWorkflow_LooksWithoutASignal(t *testing.T) {
	for name, c := range map[string]struct {
		signal bool
		took   time.Duration
	}{"nobody told it": {false, 2 * time.Minute}, "the hub told it": {true, 90 * time.Second}} {
		t.Run(name, func(t *testing.T) {
			s := handedOver(t)
			until := s.always(s.plan(), s.job(browser, testtrain.Waiting), s.job(integration, testtrain.Waiting))
			took, err := follow(t, s, func(env *testsuite.TestWorkflowEnvironment) {
				env.RegisterDelayedCallback(func() {
					until()
					s.passes()
					if c.signal {
						env.SignalWorkflow(testtrain.LookSignal, nil)
					}
				}, 90*time.Second)
			})
			require.NoError(t, err)
			assert.Equal(t, c.took, took)
			assert.Equal(t, []string{shaA}, s.started)
		})
	}
}

// Half an hour without the database, then the tests are green: the review still starts.
func TestWorkflow_ALookThatKeepsFailing(t *testing.T) {
	s := handedOver(t)
	away := s.trains.EXPECT().Train(mock.Anything, "acme", s.train.ID).Return(nil, nil, errAway)
	_, err := follow(t, s, func(env *testsuite.TestWorkflowEnvironment) {
		env.RegisterDelayedCallback(func() { away.Unset(); s.passes() }, 30*time.Minute)
	})
	require.NoError(t, err)
	assert.Equal(t, []string{shaA}, s.started)
}

func TestWorkflow_Ends(t *testing.T) {
	s := handedOver(t)
	js := []testtrain.Job{s.job(browser, testtrain.Failed), s.job(integration, testtrain.Passed)}
	s.moveTo(taskmodel.StatusInProgress)
	s.moveTo(taskmodel.StatusReview) // and no plan comes
	s.always(s.plan(js...), js...)
	took, err := follow(t, s, func(*testsuite.TestWorkflowEnvironment) {})
	require.NoError(t, err)
	assert.Equal(t, (testtrain.Settle-1)*testtrain.LookEvery, took)

	s = handedOver(t)
	s.always(s.plan(), s.job(browser, testtrain.Waiting), s.job(integration, testtrain.Waiting))
	_, err = follow(t, s, func(*testsuite.TestWorkflowEnvironment) {})
	var next *workflow.ContinueAsNewError
	require.ErrorAs(t, err, &next, "a job may wait for days")
}
