package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/reminder"
	taskmocks "iamhero.dev/internal/task/mocks"
)

func TestCreate_DefaultsEmailTargetAndSchedules(t *testing.T) {
	svc, store, sched, taskID, ctx := setup(t)
	stored(store, taskID)
	created(store)
	sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()

	r, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: " 0  9 * * 1 ", Channel: "email"})
	require.NoError(t, err)
	assert.Equal(t, "me@example.com", r.Target)
	assert.Equal(t, "0 9 * * 1", r.Cron)
	assert.True(t, r.Enabled)
}

func TestCreate_Validation(t *testing.T) {
	svc, store, _, taskID, ctx := setup(t)
	stored(store, taskID) // nothing is created or scheduled: neither call is expected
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
	svc, store, sched, taskID, ctx := setup(t)
	stored(store, taskID)
	row := created(store)
	sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(reminder.ErrInvalidCron).Once()
	store.EXPECT().Delete(inTenant("u1"), mock.Anything).Run(func(_ context.Context, id bson.ObjectID) {
		assert.Equal(t, row.ID, id, "stored reminder removed again")
	}).Return(nil).Once()
	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "99 9 * * *", Channel: "email"})
	require.ErrorIs(t, err, reminder.ErrInvalidCron)
}

func TestCreate_WithoutSchedulerIsRefused(t *testing.T) {
	_, store, _, taskID, ctx := setup(t)
	svc := newService(t, store, taskmocks.NewService(t), nil)
	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "email"})
	require.ErrorIs(t, err, reminder.ErrSchedulerOff)
}

func TestCreate_TelegramAlwaysGoesToConfiguredChat(t *testing.T) {
	svc, store, sched, taskID, ctx := setup(t)
	stored(store, taskID)

	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "telegram"})
	require.ErrorIs(t, err, reminder.ErrTelegramOff, "channel off without a chat id")

	svc.WithTelegramChat(110).WithPlanSource(plan(t, billingmodel.PlanOwner))
	created(store)
	sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	r, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "telegram", Target: "999"})
	require.NoError(t, err)
	assert.Equal(t, "110", r.Target, "a submitted target is ignored")
}

// The configured chat is the operator's: free and demo tenants never reach it (HERO-264).
func TestCreate_TelegramOnlyForOwnerPlan(t *testing.T) {
	svc, store, _, taskID, ctx := setup(t)
	stored(store, taskID)
	in := &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "telegram"}
	svc.WithTelegramChat(110)

	_, err := svc.Create(ctx, in)
	require.ErrorIs(t, err, reminder.ErrTelegramOff, "no plan source: nobody qualifies")
	for _, p := range []billingmodel.Plan{billingmodel.PlanFree, billingmodel.PlanDemo} {
		svc.WithPlanSource(plan(t, p))
		_, err = svc.Create(ctx, in)
		require.ErrorIs(t, err, reminder.ErrTelegramOff, string(p))
	}
}

// An email reminder goes to the tenant's own address only (HERO-264).
func TestCreate_EmailOnlyToOwnAddress(t *testing.T) {
	svc, store, sched, taskID, ctx := setup(t)
	stored(store, taskID)
	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "email", Target: "victim@example.org"})
	require.ErrorIs(t, err, reminder.ErrInvalidTarget)

	created(store)
	sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	r, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: "email", Target: "ME@example.com"})
	require.NoError(t, err)
	assert.Equal(t, "me@example.com", r.Target)
}
