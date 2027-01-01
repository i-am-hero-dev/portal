package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	eventservice "iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/mocks"
	"iamhero.dev/internal/orchestrator/model"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// hookOfNewSession sends the first hook of the session "new" in the folder of the project
// through the hook service, which tells opened of it.
func hookOfNewSession(t *testing.T, ctx context.Context, project bson.ObjectID, opened func(context.Context, bson.ObjectID, string) error) {
	t.Helper()
	a := mock.Anything
	storage, routes := eventmocks.NewStorage(t), eventmocks.NewRouteStorage(t)
	storage.EXPECT().FindSession(a, "new").Return(nil, nil)
	storage.EXPECT().ApplySession(a, a).Return(nil)
	storage.EXPECT().InsertEvent(a, a).Return(nil)
	storage.EXPECT().MarkOpened(a, "new", project, a).Return(true, nil).Once()
	storage.EXPECT().OpenedDone(a, "new").Return(nil).Once()
	routes.EXPECT().ListRoutes(a).Return([]eventmodel.Route{{ProjectID: project, Kind: eventmodel.RouteCwdPrefix, Pattern: "/demo"}}, nil)
	hooks, err := eventservice.New(eventservice.Config{Storage: storage, Routes: routes, Tasks: eventmocks.NewTaskResolver(t), Logger: zap.NewNop()})
	require.NoError(t, err)
	hooks.OnOpened(opened)
	_, err = hooks.Ingest(ctx, &agentevent.IngestInput{Machine: "studio", Payload: map[string]any{
		"session_id": "new", "hook_event_name": "SessionStart", "cwd": "/demo",
		"_iamhero": map[string]any{"process": map[string]any{"pid": 7.0, "tty": "ttys001"}},
	}})
	require.NoError(t, err)
}

// wakeReads are the reads that Wake makes before it decides whether to start anything.
func (r *handRig) wakeReads() {
	r.t.Helper()
	a := mock.Anything
	store, facts := r.svc.cfg.Store.(*mocks.Store), r.svc.cfg.Facts.(*mocks.RunFacts)
	r.svc.cfg.Own = svcmocks.NewOwnRuns(r.t)
	facts.EXPECT().ReviewsAll(a, r.set.ProjectID).Return(false, nil)
	facts.EXPECT().Reviews(a, r.set.ProjectID, a).Return(nil, nil)
	facts.EXPECT().Day(a, r.set.ProjectID, a, a, a, a).Return(&model.Day{}, nil)
	store.EXPECT().LastRun(a, r.set.ProjectID, a).Return(nil, nil)
	store.EXPECT().Runs(a, r.set.ProjectID, a, a).Return(nil, nil)
}

// The session a hook reports is stored for tasks, the project is woken, and that wake
// assigns to it.
func TestPickUp_TheNextWakeAssignsATask(t *testing.T) {
	r := newHand(t)
	ctx, project := tenant.Set(t.Context(), "alice"), r.set.ProjectID
	r.set.DailyUSD = 10 // Wake starts and hands out nothing on a used-up budget
	store := r.svc.cfg.Store.(*mocks.Store)
	var stored *model.Settings
	store.EXPECT().Get(mock.Anything, project).Return(r.set, nil).Once()
	store.EXPECT().Save(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, set *model.Settings, _ *orchestrator.Saving) error {
		stored = set
		return nil
	}).Once()
	var woken []bson.ObjectID
	r.svc.cfg.Wake = func(_ context.Context, id bson.ObjectID, _ []orchestrator.BudgetNotice) { woken = append(woken, id) }

	r.svc.cfg.Sessions.(*svcmocks.Sessions).EXPECT().Session(mock.Anything, project, "new").Return(&orchestrator.Session{ID: "new"}, nil).Once()

	hookOfNewSession(t, ctx, project, r.svc.PickUp)

	require.NotNil(t, stored)
	require.Equal(t, project, stored.ProjectID)
	require.Equal(t, []string{"new"}, stored.Sessions)
	require.Equal(t, []bson.ObjectID{project}, woken)

	store.EXPECT().Get(mock.Anything, project).Return(stored, nil)
	r.set = stored
	r.startable("DEMO-9", taskmodel.PriorityMedium)
	r.offers(stored.Sessions, "new")
	r.wakeReads()
	_, err := r.svc.Wake(ctx, woken[0], nil)
	require.NoError(t, err)

	require.Len(t, r.given, 1)
	assert.Equal(t, "new", r.given[0].SessionID)
	assert.Equal(t, "DEMO-9", r.given[0].Task.Key)
	assert.Equal(t, project, r.given[0].Task.ProjectID)
}
