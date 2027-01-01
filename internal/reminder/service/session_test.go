package service_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

func TestCreateSession_AnAgentStaysInTheTasksProject(t *testing.T) {
	rig, taskID, ctx := sessionSetup(t)
	stored(rig.store, taskID)                                                           // the refused one creates nothing: no Create is expected yet
	rig.sessions.EXPECT().ListRoutes(inTenant("u1")).Return([]eventmodel.Route{ // another project than the task's
		{ProjectID: bson.NewObjectID(), Kind: eventmodel.RouteCwdPrefix, Pattern: "/work/import"},
	}, nil).Once()
	at := utc.Now().Add(time.Hour)
	in := reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s1", At: &at, Message: "hi", ProjectOnly: true}
	_, err := rig.svc.Create(ctx, &in)
	require.ErrorIs(t, err, reminder.ErrSessionProject)
	in.ProjectOnly = false
	created(rig.store)
	rig.sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	_, err = rig.svc.Create(ctx, &in)
	require.NoError(t, err, "the owner is not limited")
}

func TestCreateSession_StoresSelectorAndSchedules(t *testing.T) {
	rig, taskID, ctx := sessionSetup(t)
	stored(rig.store, taskID)
	created(rig.store)
	rig.sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	at := utc.Now().Add(time.Hour)
	r, err := rig.svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s1", At: &at, Message: " run the job "})
	require.NoError(t, err)
	assert.Equal(t, "s1", r.SessionID)
	assert.Equal(t, "import worker", r.SessionName, "the owner's title is the name")
	assert.Equal(t, "/work/import", r.Cwd)
	assert.Equal(t, "mac", r.Machine)
	assert.Equal(t, "run the job", r.Message)
	assert.True(t, r.IsOneTime())
	assert.Empty(t, r.Cron)

	created(rig.store)
	rig.sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	r, err = rig.svc.Create(actor.WithOwner(ctx, "alice"), &reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s1", At: &at, Message: "again"})
	require.NoError(t, err)
	assert.Equal(t, "alice", r.OwnerID, "whose session it is for")
}

func TestCreateSession_OtherTenantsSessionIsNotFound(t *testing.T) {
	rig, taskID, ctx := sessionSetup(t)
	stored(rig.store, taskID) // nothing is created or scheduled: neither call is expected
	at := utc.Now().Add(time.Hour)
	_, err := rig.svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s2", At: &at, Message: "hi"})
	require.ErrorIs(t, err, reminder.ErrSessionNotFound)
}

func TestCreateSession_Validation(t *testing.T) {
	rig, taskID, ctx := sessionSetup(t)
	stored(rig.store, taskID)
	future, past := utc.Now().Add(time.Hour), utc.Now().Add(-time.Minute)
	cases := map[string]struct {
		in   *reminder.CreateInput
		want error
	}{
		"no text":      {&reminder.CreateInput{TaskID: taskID, SessionID: "s1", At: &future}, reminder.ErrSessionText},
		"long text":    {&reminder.CreateInput{TaskID: taskID, SessionID: "s1", At: &future, Message: strings.Repeat("x", 4001)}, reminder.ErrSessionText},
		"no when":      {&reminder.CreateInput{TaskID: taskID, SessionID: "s1", Message: "hi"}, reminder.ErrSessionWhen},
		"both":         {&reminder.CreateInput{TaskID: taskID, SessionID: "s1", Message: "hi", At: &future, Cron: "0 2 * * *"}, reminder.ErrSessionWhen},
		"past":         {&reminder.CreateInput{TaskID: taskID, SessionID: "s1", Message: "hi", At: &past}, reminder.ErrAtNotFuture},
		"bad cron":     {&reminder.CreateInput{TaskID: taskID, SessionID: "s1", Message: "hi", Cron: "nightly"}, reminder.ErrInvalidCron},
		"unknown sess": {&reminder.CreateInput{TaskID: taskID, SessionID: "nope", Message: "hi", At: &future}, reminder.ErrSessionNotFound},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			c.in.Channel = "session"
			_, err := rig.svc.Create(ctx, c.in)
			require.ErrorIs(t, err, c.want)
		})
	}
}

func TestCreateSession_CronStaysAvailable(t *testing.T) {
	rig, taskID, ctx := sessionSetup(t)
	stored(rig.store, taskID)
	created(rig.store)
	rig.sched.EXPECT().Upsert(mock.Anything, mock.Anything).Return(nil).Once()
	r, err := rig.svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s1", Cron: " 0  2 * * * ", Message: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "0 2 * * *", r.Cron)
	assert.False(t, r.IsOneTime())
}

func TestCreateSession_OffWithoutSessions(t *testing.T) {
	svc, store, _, taskID, ctx := setup(t)
	stored(store, taskID)
	at := utc.Now().Add(time.Hour)
	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s1", At: &at, Message: "hi"})
	require.ErrorIs(t, err, reminder.ErrSessionsOff)
}
