package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	enumspb "go.temporal.io/api/enums/v1"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/temporal"

	"iamhero.dev/pkg/temporaltest"
)

// The schedule starts this workflow by its name. A short GitHub outage is retried within
// the same run, a long one fails it. That the last good copy stays then is
// TestStoredSkill_UsesOldCopyDuringFailedRefresh of the assistant.
func TestGoalsSkill_ScheduledWorkflowRetriesARefresh(t *testing.T) {
	for name, c := range map[string]struct{ failures, calls int }{
		"GitHub answers":  {0, 1},
		"a short outage":  {2, 3},
		"it stays silent": {9, 5},
	} {
		t.Run(name, func(t *testing.T) {
			calls, env := 0, temporaltest.NewEnv()
			registerGoalsSkill(env, func(context.Context) error {
				if calls++; calls <= c.failures {
					return errors.New("outage")
				}
				return nil
			})
			env.ExecuteWorkflow(goalsSkillRefresh)
			require.True(t, env.IsWorkflowCompleted())
			require.Equal(t, c.calls, calls)
			require.Equal(t, c.failures >= c.calls, env.GetWorkflowError() != nil)
		})
	}
}

// The first start creates the schedule, which runs at once; a later start
// finds it and triggers a run.
func TestGoalsSkill_EveryStartRefreshes(t *testing.T) {
	ctx := context.Background()
	immediate := mock.MatchedBy(func(o client.ScheduleOptions) bool {
		return o.ID == goalsSkillSchedule && o.TriggerImmediately && o.Spec.Intervals[0].Every == 24*time.Hour
	})
	first := mocks.NewScheduleClient(t)
	first.On("Create", mock.Anything, immediate).Return(nil, nil).Once()
	require.NoError(t, scheduleGoalsSkill(ctx, first, "q"))

	later, handle := mocks.NewScheduleClient(t), mocks.NewScheduleHandle(t)
	later.On("Create", mock.Anything, immediate).Return(nil, temporal.ErrScheduleAlreadyRunning).Once()
	later.On("GetHandle", mock.Anything, goalsSkillSchedule).Return(handle).Once()
	handle.On("Trigger", mock.Anything, client.ScheduleTriggerOptions{Overlap: enumspb.SCHEDULE_OVERLAP_POLICY_SKIP}).Return(nil).Once()
	require.NoError(t, scheduleGoalsSkill(ctx, later, "q"))
}
