package service_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/orchestrator/service"
	servicemocks "iamhero.dev/internal/orchestrator/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// The read is made as the owner of the settings, and a hand-out that is off does not narrow it.
func TestCriticalStep(t *testing.T) {
	project := bson.NewObjectID()
	want := &orchestrator.CriticalStep{TaskKey: "DEMO-1", Step: orchestrator.CriticalToStart}
	store, events := mocks.NewStore(t), mocks.NewEvents(t)
	store.EXPECT().Get(mock.Anything, project).Return(&model.Settings{ProjectID: project, OwnerID: "alice", HandOut: model.HandOutOff}, nil)
	asked := false
	events.EXPECT().CriticalOpen(mock.Anything, project, mock.Anything, mock.Anything).RunAndReturn(
		func(ctx context.Context, _ bson.ObjectID, _ time.Time, may func(context.Context, *taskmodel.Task) error) (*orchestrator.CriticalStep, error) {
			assert.Equal(t, "alice", actor.OwnerOr(ctx, ""))
			require.NoError(t, may(ctx, &taskmodel.Task{}))
			return want, nil
		})
	cfg := &service.Config{
		Store: store, Facts: mocks.NewRunFacts(t), Events: events, Tasks: servicemocks.NewTasks(t), Sessions: servicemocks.NewSessions(t), Logger: zap.NewNop(),
		MayStart: func(context.Context, *taskmodel.Task) (bool, error) { asked = true; return false, nil },
	}
	svc, err := service.New(cfg)
	require.NoError(t, err)
	got, err := svc.CriticalStep(t.Context(), project)
	require.NoError(t, err)
	assert.Equal(t, want, got)
	assert.True(t, asked)

	cfg.MayStart = nil
	svc, err = service.New(cfg)
	require.NoError(t, err)
	_, err = svc.CriticalStep(t.Context(), project)
	assert.ErrorContains(t, err, "no rule says what may start")
}

// A critical task whose text was sent back is named with the one step that goes out for it,
// also when a commit of it was sent back too.
func TestCriticalStep_OnlyTheTextCanBeSettled(t *testing.T) {
	for name, was := range map[string]string{"to start": orchestrator.CriticalToStart, "a back": orchestrator.CriticalBack} {
		t.Run(name, func(t *testing.T) {
			project := bson.NewObjectID()
			store, events := mocks.NewStore(t), mocks.NewEvents(t)
			store.EXPECT().Get(mock.Anything, project).Return(&model.Settings{ProjectID: project}, nil)
			events.EXPECT().CriticalOpen(mock.Anything, project, mock.Anything, mock.Anything).RunAndReturn(
				func(ctx context.Context, _ bson.ObjectID, _ time.Time, may func(context.Context, *taskmodel.Task) error) (*orchestrator.CriticalStep, error) {
					err := may(ctx, &taskmodel.Task{Key: "DEMO-1"})
					return &orchestrator.CriticalStep{TaskKey: "DEMO-1", Step: was}, err
				})
			svc, err := service.New(&service.Config{
				Store: store, Facts: mocks.NewRunFacts(t), Events: events, Tasks: servicemocks.NewTasks(t), Sessions: servicemocks.NewSessions(t), Logger: zap.NewNop(),
				MayStart: func(context.Context, *taskmodel.Task) (bool, error) { return true, nil },
			})
			require.NoError(t, err)

			for range 2 { // a retry says the same
				got, err := svc.CriticalStep(t.Context(), project)
				require.NoError(t, err)
				assert.Equal(t, &orchestrator.CriticalStep{TaskKey: "DEMO-1", Step: orchestrator.CriticalSettle}, got)
			}
		})
	}
}
