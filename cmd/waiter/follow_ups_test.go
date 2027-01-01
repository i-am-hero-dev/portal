package main

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/client"
	"go.temporal.io/sdk/mocks"
	"go.temporal.io/sdk/workflow"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	"iamhero.dev/internal/event"
	projectstore "iamhero.dev/internal/project/storage"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	workermocks "iamhero.dev/pkg/temporaltest/mocks"
)

// Without the GitHub App and the test train a runner still posts checks: what they leave
// to file has its schedule.
func TestWireAutoMerge_WithoutTheAppFollowUpsAreFiled(t *testing.T) {
	// The wiring asks the database nothing; at this address nobody would answer.
	mc, err := mongo.Connect(options.Client().ApplyURI("mongodb://127.0.0.1:1"))
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, mc.Disconnect(context.Background())) })
	ses, log, cfg := mg.NewSessionFromClient(mc, "none"), zap.NewNop(), &config.Config{}
	cfg.Temporal.TaskQueue = "q"
	schedules, tc, w := mocks.NewScheduleClient(t), mocks.NewClient(t), workermocks.NewWorker(t)
	var names []string
	w.EXPECT().RegisterWorkflowWithOptions(mock.Anything, mock.Anything).Run(func(_ any, o workflow.RegisterOptions) {
		names = append(names, o.Name)
	})
	w.EXPECT().RegisterActivityWithOptions(mock.Anything, mock.Anything).Run(func(_ any, o activity.RegisterOptions) {
		names = append(names, o.Name)
	})
	tc.On("ScheduleClient").Return(schedules)
	schedules.On("Create", mock.Anything, mock.MatchedBy(func(o client.ScheduleOptions) bool {
		return o.Action.(*client.ScheduleWorkflowAction).TaskQueue == "q"
	})).Return(nil, nil).Once()
	require.NoError(t, wireAutoMerge(w, tc, nil, cfg, ses, nil, taskstore.NewMongoStorage(ses, log), projectstore.NewMongoStorage(ses, log), nil, event.NewNoopPublisher(log), log))
	require.Equal(t, []string{"reaction.plan_sweep", "reaction.plan_sweep_once"}, names)
}
