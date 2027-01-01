package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	billingmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/service/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// A message to a session is its person's own even on a shared task; the other
// reminders of the task are everybody's.
func TestSharedTenant_SessionMessagesAreOnePersons(t *testing.T) {
	svc, store, sched, taskID, ctx := setup(t)
	tid, err := bson.ObjectIDFromHex(taskID)
	require.NoError(t, err)
	message := &model.Reminder{TenantID: tenant.Get(ctx), TaskID: tid, Channel: model.ChannelSession, OwnerID: "alice", Cwd: "/home/alice/app", Enabled: true, ID: bson.NewObjectID()}
	mail := &model.Reminder{TenantID: tenant.Get(ctx), TaskID: tid, Channel: model.ChannelEmail, Enabled: true, ID: bson.NewObjectID()}
	stored(store, taskID, message, mail)

	alice, bob := actor.WithOwner(ctx, "alice"), actor.WithOwner(ctx, "bob")
	list, err := svc.ListByTask(alice, taskID)
	require.NoError(t, err)
	assert.Len(t, list, 2)
	list, err = svc.ListByTask(bob, taskID)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Equal(t, model.ChannelEmail, list[0].Channel)

	_, err = svc.SetEnabled(bob, message.ID.Hex(), false)
	require.ErrorIs(t, err, reminder.ErrReminderNotFound)
	require.ErrorIs(t, svc.Delete(bob, message.ID.Hex()), reminder.ErrReminderNotFound)
	for _, r := range []*model.Reminder{message, mail} { // one delete each: bob's refused one does not count
		sched.EXPECT().Delete(mock.Anything, r.ID.Hex()).Return(nil).Once()
		store.EXPECT().Delete(inTenant("u1"), r.ID).Return(nil).Once()
	}
	require.NoError(t, svc.Delete(alice, message.ID.Hex()))
	require.NoError(t, svc.Delete(bob, mail.ID.Hex()))
}

// The limit of a task counts what the person sees: another member's messages to
// their sessions do not use it up.
func TestSharedTenant_LimitCountsOnesOwnMessages(t *testing.T) {
	svc, store, sched, taskID, ctx := setup(t)
	tid, err := bson.ObjectIDFromHex(taskID)
	require.NoError(t, err)
	var rows []*model.Reminder
	for range 50 {
		rows = append(rows, &model.Reminder{ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), TaskID: tid, Channel: model.ChannelSession, OwnerID: "alice", Enabled: true})
	}
	stored(store, taskID, rows...)
	created(store) // bob's
	sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	in := func() *reminder.CreateInput {
		return &reminder.CreateInput{TaskID: taskID, Channel: model.ChannelEmail, Cron: "0 9 * * *"}
	}
	_, err = svc.Create(actor.WithOwner(ctx, "alice"), in())
	require.ErrorIs(t, err, reminder.ErrTooManyReminders)
	_, err = svc.Create(actor.WithOwner(ctx, "bob"), in())
	require.NotErrorIs(t, err, reminder.ErrTooManyReminders)
}

// The Telegram chat is the operator's own: being a member of their tenant does
// not let one write to it.
func TestSharedTenant_TelegramAsksForThePersonsPlan(t *testing.T) {
	svc, store, sched, taskID, ctx := setup(t)
	stored(store, taskID)
	created(store) // alice's
	sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	plans := mocks.NewPlanSource(t) // alice, and the tenant they own, are on the owner plan
	plans.EXPECT().PlanOf(mock.Anything, "bob").Return(billingmodel.PlanFree, nil).Once()
	plans.EXPECT().PlanOf(mock.Anything, "alice").Return(billingmodel.PlanOwner, nil).Once()
	svc.WithTelegramChat(110).WithPlanSource(plans)
	in := &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * *", Channel: model.ChannelTelegram}
	_, err := svc.Create(actor.WithOwner(ctx, "bob"), in)
	require.ErrorIs(t, err, reminder.ErrTelegramOff)
	_, err = svc.Create(actor.WithOwner(ctx, "alice"), in)
	require.NoError(t, err)
}
