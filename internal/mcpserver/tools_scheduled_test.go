package mcpserver_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reminder"
	remindermodel "iamhero.dev/internal/reminder/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// scheduled records what the tools ask the reminder service to do; items are stored before.
type scheduled struct {
	created []*reminder.CreateInput
	items   []*remindermodel.Reminder
	deleted []string
}

func scheduledMock(t *testing.T, f *scheduled) *mocks.ScheduledMessages {
	m := mocks.NewScheduledMessages(t)
	m.EXPECT().Create(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *reminder.CreateInput) (*remindermodel.Reminder, error) {
		f.created = append(f.created, in)
		return &remindermodel.Reminder{ID: bson.NewObjectID(), Channel: in.Channel, At: in.At, SessionID: in.SessionID, Message: in.Message, Enabled: true}, nil
	}).Maybe()
	m.EXPECT().ListByTask(mock.Anything, mock.Anything).Return(f.items, nil).Maybe()
	m.EXPECT().Delete(mock.Anything, mock.Anything).Run(func(_ context.Context, id string) { f.deleted = append(f.deleted, id) }).Return(nil).Maybe()
	return m
}

func scheduledServer(t *testing.T, f *scheduled) *mcpserver.Server {
	return mcpserver.Bare(&mcpserver.Config{
		Tasks:     mcpserver.OneTask(t, &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-1"}),
		Scheduled: scheduledMock(t, f), Logger: zap.NewNop(),
	})
}

func TestScheduleSessionMessage_ParsesZoneToUTC(t *testing.T) {
	f := &scheduled{}
	at := utc.Now().Add(time.Hour).Truncate(time.Second)
	local := at.In(time.FixedZone("EET", 2*3600)).Format(time.RFC3339)
	_, out, err := mcpserver.ScheduleSessionMessage(scheduledServer(t, f), context.Background(), nil, mcpserver.ScheduleSessionMessageIn{
		TaskKey: "HERO-1", SessionID: "s1", At: local, Text: "run the job",
	})
	require.NoError(t, err)
	require.Len(t, f.created, 1)
	assert.Equal(t, remindermodel.ChannelSession, f.created[0].Channel)
	assert.True(t, f.created[0].At.Equal(at))
	assert.Equal(t, time.UTC, f.created[0].At.Location())
	assert.Equal(t, "scheduled", out.Status)
	assert.Equal(t, at.Format(time.RFC3339), out.Message.At)

	_, _, err = mcpserver.ScheduleSessionMessage(scheduledServer(t, f), context.Background(), nil, mcpserver.ScheduleSessionMessageIn{
		TaskKey: "HERO-1", SessionID: "s1", At: "tonight", Text: "x",
	})
	require.ErrorIs(t, err, reminder.ErrAtFormat)
}

func TestCancelScheduledMessage_OnlySessionMessagesOfTheTask(t *testing.T) {
	session := &remindermodel.Reminder{ID: bson.NewObjectID(), Channel: remindermodel.ChannelSession}
	email := &remindermodel.Reminder{ID: bson.NewObjectID(), Channel: remindermodel.ChannelEmail}
	f := &scheduled{items: []*remindermodel.Reminder{session, email}}
	srv := scheduledServer(t, f)

	_, out, err := mcpserver.CancelScheduledMessage(srv, context.Background(), nil, mcpserver.CancelScheduledMessageIn{TaskKey: "HERO-1", ID: session.ID.Hex()})
	require.NoError(t, err)
	assert.Equal(t, "cancelled", out.Status)
	assert.Equal(t, []string{session.ID.Hex()}, f.deleted)

	_, _, err = mcpserver.CancelScheduledMessage(srv, context.Background(), nil, mcpserver.CancelScheduledMessageIn{TaskKey: "HERO-1", ID: email.ID.Hex()})
	require.Error(t, err, "an email reminder is not a scheduled message")
	_, _, err = mcpserver.CancelScheduledMessage(srv, context.Background(), nil, mcpserver.CancelScheduledMessageIn{TaskKey: "HERO-1", ID: bson.NewObjectID().Hex()})
	require.Error(t, err)
	assert.Len(t, f.deleted, 1)
}
