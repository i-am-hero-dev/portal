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
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
)

func logService(t *testing.T, store *mocks.Store, facts *mocks.RunFacts, calls *mocks.Calls) *service.Service {
	cfg := &service.Config{Store: store, Facts: facts, Events: mocks.NewEvents(t), Tasks: svcmocks.NewTasks(t), Sessions: svcmocks.NewSessions(t), Logger: zap.NewNop()}
	if calls != nil {
		cfg.Calls = calls
	}
	svc, err := service.New(cfg)
	require.NoError(t, err)
	return svc
}

// The order of the pages and the cursor are the storage's; here is what a page holds.
func TestLog_APageWithResults(t *testing.T) {
	store, facts := mocks.NewStore(t), mocks.NewRunFacts(t)
	svc := logService(t, store, facts, nil)
	project := bson.NewObjectID()
	runs := make([]model.Run, service.LogPage+1)
	for i := range runs {
		runs[i] = model.Run{RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, Log: model.NewLog(nil)}
	}
	runs[2].Done = true
	before := orchestrator.RunCursor{At: time.Unix(100, 0)}
	store.EXPECT().LoggedRuns(mock.Anything, project, time.Time{}, before, service.LogPage+1).Return(runs, nil).Once()
	went := orchestrator.Result{Failed: "the time is up", USD: 0.25, Mine: true}
	facts.EXPECT().Results(mock.Anything, mock.Anything).Return(map[bson.ObjectID]orchestrator.Result{runs[0].RunID: went}, nil)

	page, older, err := svc.Log(context.Background(), project, before)
	require.NoError(t, err)
	assert.True(t, older)
	require.Len(t, page, service.LogPage)
	assert.Equal(t, went.OfTick(&runs[0]), page[0].Result)
	assert.False(t, page[0].Gone)
	assert.True(t, page[1].Gone, "its run is not stored")
	assert.False(t, page[2].Gone, "it is known to be over")

	store.EXPECT().LoggedRuns(mock.Anything, project, time.Time{}, orchestrator.RunCursor{}, 3).Return(runs[:2], nil).Once()
	page, older, err = svc.RunsSince(context.Background(), project, time.Time{}, orchestrator.RunCursor{}, 2)
	require.NoError(t, err)
	assert.False(t, older)
	assert.Len(t, page, 2)

	log := model.NewLog([]model.Reason{{Kind: model.EventHeartbeat}})
	store.EXPECT().RunLog(mock.Anything, runs[0].RunID).Return(log, nil)
	got, err := svc.Woke(context.Background(), runs[0].RunID)
	require.NoError(t, err)
	assert.Same(t, log, got)
}

// The calls of a run are the session's: only who hosted it reads them.
func TestRunCalls_WhoReadsThem(t *testing.T) {
	store, facts, calls := mocks.NewStore(t), mocks.NewRunFacts(t), mocks.NewCalls(t)
	svc := logService(t, store, facts, calls)
	project, run := bson.NewObjectID(), &model.Run{RunID: bson.NewObjectID(), Role: model.RoleOrchestrator, Log: model.NewLog(nil)}
	store.EXPECT().OwnRun(mock.Anything, project, run.RunID).Return(run, nil)
	other := bson.NewObjectID()
	store.EXPECT().OwnRun(mock.Anything, other, run.RunID).Return(nil, orchestrator.ErrNoRun)
	_, _, _, _, err := svc.RunCalls(context.Background(), other, run.RunID, 0, 1)
	require.ErrorIs(t, err, orchestrator.ErrNoRun)

	facts.EXPECT().Results(mock.Anything, mock.Anything).Return(map[bson.ObjectID]orchestrator.Result{run.RunID: {}}, nil).Once()
	_, _, _, _, err = svc.RunCalls(context.Background(), project, run.RunID, 0, 1)
	require.ErrorIs(t, err, orchestrator.ErrNotYours)
}
