package service_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/reminder"
	remindermocks "iamhero.dev/internal/reminder/mocks"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/service"
	"iamhero.dev/internal/reminder/service/mocks"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

func inTenant(id string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == id })
}

func newService(t *testing.T, store reminder.Storage, tasks *taskmocks.Service, sched reminder.Scheduler) *service.Service {
	t.Helper()
	email := func(context.Context, string) (string, error) { return "me@example.com", nil }
	svc, err := service.New(store, tasks, sched, email, zap.NewNop())
	require.NoError(t, err)
	return svc
}

func setup(t *testing.T) (*service.Service, *remindermocks.Storage, *remindermocks.Scheduler, string, context.Context) {
	t.Helper()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	tasks := taskmocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, tk.ID.Hex()).Return(tk, nil).Maybe()
	store, sched := remindermocks.NewStorage(t), remindermocks.NewScheduler(t)
	return newService(t, store, tasks, sched), store, sched, tk.ID.Hex(), tenant.Set(context.Background(), "u1")
}

// stored is what the storage holds on the task: the list and each row by its id.
func stored(store *remindermocks.Storage, taskID string, rows ...*model.Reminder) *remindermocks.Storage_FindByTask_Call {
	for _, r := range rows {
		store.EXPECT().FindByID(inTenant("u1"), r.ID).Return(r, nil).Maybe()
	}
	onTask := mock.MatchedBy(func(id bson.ObjectID) bool { return id.Hex() == taskID })
	// The service filters the list in place, so each call gets its own.
	return store.EXPECT().FindByTask(inTenant("u1"), onTask).RunAndReturn(func(context.Context, bson.ObjectID) ([]*model.Reminder, error) {
		return slices.Clone(rows), nil
	})
}

// created expects one new reminder and returns it, filled in once it is stored.
func created(store *remindermocks.Storage) *model.Reminder {
	got := &model.Reminder{}
	store.EXPECT().Create(inTenant("u1"), mock.Anything).RunAndReturn(func(_ context.Context, r *model.Reminder) error {
		r.ID = bson.NewObjectID()
		*got = *r
		return nil
	}).Once()
	return got
}

func plan(t *testing.T, p billingmodel.Plan) *mocks.PlanSource {
	t.Helper()
	plans := mocks.NewPlanSource(t)
	plans.EXPECT().PlanOf(mock.Anything, "u1").Return(p, nil).Once()
	return plans
}

type sessionRig struct {
	svc      *service.Service
	store    *remindermocks.Storage
	sched    *remindermocks.Scheduler
	sessions *mocks.SessionLookup
}

// sessionSetup knows the session s1 of the tenant u1; any other id is not found there.
func sessionSetup(t *testing.T) (*sessionRig, string, context.Context) {
	t.Helper()
	svc, store, sched, taskID, ctx := setup(t)
	sessions := mocks.NewSessionLookup(t)
	s1 := &eventmodel.Session{SessionID: "s1", Title: "import worker", Name: "auto", Cwd: "/work/import", Machine: "mac"}
	sessions.EXPECT().FindSession(inTenant("u1"), "s1").Return(s1, nil).Maybe()
	sessions.EXPECT().FindSession(inTenant("u1"), mock.MatchedBy(func(id string) bool { return id != "s1" })).
		Return(nil, agentevent.ErrSessionNotFound).Maybe()
	svc.WithSessions(sessions)
	return &sessionRig{svc: svc, store: store, sched: sched, sessions: sessions}, taskID, ctx
}
