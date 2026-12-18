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

	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/service"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
)

// memStore is an in-memory reminder.Storage.
type memStore struct {
	items map[bson.ObjectID]*model.Reminder
}

func (m *memStore) Create(_ context.Context, r *model.Reminder) error {
	r.ID = bson.NewObjectID()
	m.items[r.ID] = r
	return nil
}

func (m *memStore) FindByID(_ context.Context, id bson.ObjectID) (*model.Reminder, error) {
	if r, ok := m.items[id]; ok {
		return r, nil
	}
	return nil, reminder.ErrReminderNotFound
}

func (m *memStore) FindByTask(_ context.Context, taskID bson.ObjectID) ([]*model.Reminder, error) {
	out := []*model.Reminder{}
	for _, r := range m.items {
		if r.TaskID == taskID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (m *memStore) SetEnabled(_ context.Context, id bson.ObjectID, on bool) error {
	m.items[id].Enabled = on
	return nil
}

func (m *memStore) Delete(_ context.Context, id bson.ObjectID) error {
	delete(m.items, id)
	return nil
}

func (m *memStore) RecordRun(context.Context, bson.ObjectID, time.Time, string, bool) error {
	return nil
}

func (m *memStore) Disable(_ context.Context, id bson.ObjectID) error {
	m.items[id].Enabled = false
	return nil
}

func (m *memStore) FindAllEnabled(context.Context) ([]*model.Reminder, error) { return nil, nil }

func (m *memStore) EnsureIndexes(context.Context) error { return nil }

// fakeScheduler records schedule calls and can fail.
type fakeScheduler struct {
	upserts, deletes int
	fail             error
}

func (f *fakeScheduler) Upsert(context.Context, *model.Reminder) error {
	f.upserts++
	return f.fail
}

func (f *fakeScheduler) Delete(context.Context, string) error {
	f.deletes++
	return nil
}

func setup(t *testing.T, sched reminder.Scheduler) (*service.Service, *memStore, string, context.Context) {
	t.Helper()
	tk := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}
	tasks := taskmocks.NewService(t)
	tasks.EXPECT().GetByID(mock.Anything, tk.ID.Hex()).Return(tk, nil).Maybe()
	store := &memStore{items: map[bson.ObjectID]*model.Reminder{}}
	email := func(context.Context, string) (string, error) { return "me@example.com", nil }
	svc, err := service.New(store, tasks, sched, email, zap.NewNop())
	require.NoError(t, err)
	return svc, store, tk.ID.Hex(), tenant.Set(context.Background(), "u1")
}

func TestCreate_DefaultsEmailTargetAndSchedules(t *testing.T) {
	sched := &fakeScheduler{}
	svc, _, taskID, ctx := setup(t, sched)

	r, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: " 0  9 * * 1 ", Channel: "email"})
	require.NoError(t, err)
	assert.Equal(t, "me@example.com", r.Target)
	assert.Equal(t, "0 9 * * 1", r.Cron)
	assert.True(t, r.Enabled)
	assert.Equal(t, 1, sched.upserts)
}

func TestCreate_Validation(t *testing.T) {
	svc, _, taskID, ctx := setup(t, &fakeScheduler{})
	cases := map[string]*reminder.CreateInput{
		"bad cron":     {TaskID: taskID, Cron: "every day", Channel: "email"},
		"bad channel":  {TaskID: taskID, Cron: "0 9 * * *", Channel: "slack"},
		"http webhook": {TaskID: taskID, Cron: "0 9 * * *", Channel: "webhook", Target: "http://example.com"},
		"private hook": {TaskID: taskID, Cron: "0 9 * * *", Channel: "webhook", Target: "https://10.1.2.3/h"},
		"bad email":    {TaskID: taskID, Cron: "0 9 * * *", Channel: "email", Target: "nope"},
	}
	for name, in := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := svc.Create(ctx, in)
			require.Error(t, err)
		})
	}
}

func TestCreate_RollsBackWhenScheduleFails(t *testing.T) {
	sched := &fakeScheduler{fail: reminder.ErrInvalidCron}
	svc, store, taskID, ctx := setup(t, sched)
	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "99 9 * * *", Channel: "email"})
	require.ErrorIs(t, err, reminder.ErrInvalidCron)
	assert.Empty(t, store.items, "stored reminder removed again")
}

func TestCreate_WithoutSchedulerIsRefused(t *testing.T) {
	svc, _, taskID, ctx := setup(t, nil)
	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "email"})
	require.ErrorIs(t, err, reminder.ErrSchedulerOff)
}

type fixedPlan billingmodel.Plan

func (f fixedPlan) PlanOf(context.Context, string) (billingmodel.Plan, error) {
	return billingmodel.Plan(f), nil
}

func TestCreate_TelegramAlwaysGoesToConfiguredChat(t *testing.T) {
	svc, _, taskID, ctx := setup(t, &fakeScheduler{})

	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "telegram"})
	require.ErrorIs(t, err, reminder.ErrTelegramOff, "channel off without a chat id")

	svc.WithTelegramChat(110).WithPlanSource(fixedPlan(billingmodel.PlanOwner))
	r, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "telegram", Target: "999"})
	require.NoError(t, err)
	assert.Equal(t, "110", r.Target, "a submitted target is ignored")
}

// The configured chat is the operator's: free and demo tenants never reach it (HERO-264).
func TestCreate_TelegramOnlyForOwnerPlan(t *testing.T) {
	svc, _, taskID, ctx := setup(t, &fakeScheduler{})
	in := &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "telegram"}
	svc.WithTelegramChat(110)

	_, err := svc.Create(ctx, in)
	require.ErrorIs(t, err, reminder.ErrTelegramOff, "no plan source: nobody qualifies")
	for _, p := range []billingmodel.Plan{billingmodel.PlanFree, billingmodel.PlanDemo} {
		svc.WithPlanSource(fixedPlan(p))
		_, err = svc.Create(ctx, in)
		require.ErrorIs(t, err, reminder.ErrTelegramOff, string(p))
	}
}

// An email reminder goes to the tenant's own address only (HERO-264).
func TestCreate_EmailOnlyToOwnAddress(t *testing.T) {
	svc, _, taskID, ctx := setup(t, &fakeScheduler{})
	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "email", Target: "victim@example.org"})
	require.ErrorIs(t, err, reminder.ErrInvalidTarget)

	r, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "email", Target: "ME@example.com"})
	require.NoError(t, err)
	assert.Equal(t, "me@example.com", r.Target)
}
