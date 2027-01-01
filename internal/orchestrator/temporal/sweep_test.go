package temporal

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	sdktemporal "go.temporal.io/sdk/temporal"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/temporaltest"
	"iamhero.dev/pkg/tenant"
)

// The nudge of the owner's step got lost, and nothing else happens: what the schedule
// starts nudges every active project, in less than the 5 minutes that were promised.
func TestSweep_ALostNudgeIsMadeGood(t *testing.T) {
	one, other := bson.NewObjectID(), bson.NewObjectID()
	d := &desk{
		active: []model.Settings{{TenantID: "alice", ProjectID: one}, {TenantID: "bob", ProjectID: other}},
		fails:  errors.New("temporal is away"),
	}
	n := &Nudges{Orchestrators: d, Temporal: d, Queue: "main", Log: zap.NewNop()}
	n.Keep(tenant.Set(t.Context(), "alice"), one, nil)
	d.sent, d.fails = nil, nil

	var made client.ScheduleOptions
	schedules, c := &mocks.ScheduleClient{}, &mocks.Client{}
	c.On("ScheduleClient").Return(schedules)
	schedules.On("Create", mock.Anything, mock.Anything).Return(nil, nil).Once().Run(func(args mock.Arguments) { made = args.Get(1).(client.ScheduleOptions) })
	require.NoError(t, EnsureSweepSchedule(t.Context(), c, "main"))
	require.Len(t, made.Spec.Intervals, 1)
	// The look has the rest of the 5 minutes.
	assert.LessOrEqual(t, made.Spec.Intervals[0].Every+Gather, 4*time.Minute)
	assert.Equal(t, enumspb.SCHEDULE_OVERLAP_POLICY_SKIP, made.Overlap)
	action := made.Action.(*client.ScheduleWorkflowAction)
	assert.Equal(t, "main", action.TaskQueue)
	assert.Less(t, action.WorkflowExecutionTimeout, made.Spec.Intervals[0].Every, "one that hangs does not cost the next one")

	env := temporaltest.NewEnv()
	RegisterSweep(env, n)
	env.ExecuteWorkflow(action.Workflow)
	require.NoError(t, env.GetWorkflowError())
	assert.Equal(t, []string{
		"alice orchestrator-wake-" + one.Hex() + " look main", "bob orchestrator-wake-" + other.Hex() + " look main",
	}, d.sent)

	schedules.On("Create", mock.Anything, mock.Anything).Return(nil, sdktemporal.ErrScheduleAlreadyRunning).Once()
	require.NoError(t, EnsureSweepSchedule(context.Background(), c, "main"), "it is there since the last start")
	schedules.On("Create", mock.Anything, mock.Anything).Return(nil, errors.New("away")).Once()
	require.Error(t, EnsureSweepSchedule(context.Background(), c, "main"))
}
