package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"

	"iamhero.dev/pkg/temporaltest"
)

type waits struct {
	runs int
	err  error
}

func (w *waits) Run(context.Context) error {
	w.runs++
	return w.err
}

// A wait that becomes too old right after a run is ended by the next one, which has to be over
// 5 minutes later. A run that fails is not repeated: the next one comes soon.
func TestWaits_WithinFiveMinutes(t *testing.T) {
	var made client.ScheduleOptions
	schedules, c := &mocks.ScheduleClient{}, &mocks.Client{}
	c.On("ScheduleClient").Return(schedules)
	schedules.On("Create", mock.Anything, mock.Anything).Return(nil, nil).Once().Run(func(args mock.Arguments) { made = args.Get(1).(client.ScheduleOptions) })
	require.NoError(t, EnsureWaitsSchedule(t.Context(), c, "main"))
	action := made.Action.(*client.ScheduleWorkflowAction)
	assert.LessOrEqual(t, made.Spec.Intervals[0].Every+action.WorkflowExecutionTimeout, 5*time.Minute)
	assert.Less(t, action.WorkflowExecutionTimeout, made.Spec.Intervals[0].Every, "one that hangs does not cost the next one")

	for _, err := range []error{nil, errors.New("away")} {
		w, env := &waits{err: err}, temporaltest.NewEnv()
		RegisterWaits(env, w)
		env.ExecuteWorkflow(action.Workflow)
		assert.Equal(t, err != nil, env.GetWorkflowError() != nil)
		assert.Equal(t, 1, w.runs)
	}
}
