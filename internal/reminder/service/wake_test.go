package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/pkg/utc"
)

// The wake-ups are the system's: nobody lists, stops, deletes or makes one.
func TestWake_IsNotManagedByHand(t *testing.T) {
	svc, store, sched, taskID, ctx := setup(t)
	stored(store, taskID).Once() // before anything is made
	row := created(store)
	sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	made, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * 1", Channel: model.ChannelEmail})
	require.NoError(t, err)
	at := utc.Now()
	r := &model.Reminder{ID: bson.NewObjectID(), TenantID: "u1", TaskID: made.TaskID, Channel: model.ChannelWake, At: &at, Enabled: true}
	stored(store, taskID, row, r)

	list, err := svc.ListByTask(ctx, taskID)
	require.NoError(t, err)
	assert.Equal(t, []*model.Reminder{made}, list, "the wake-up is not listed")
	_, err = svc.SetEnabled(ctx, r.ID.Hex(), false)
	require.ErrorIs(t, err, reminder.ErrReminderNotFound)
	require.ErrorIs(t, svc.Delete(ctx, r.ID.Hex()), reminder.ErrReminderNotFound)
	_, err = svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Cron: "0 9 * * 1", Channel: model.ChannelWake})
	require.ErrorIs(t, err, reminder.ErrInvalidChannel)
}
