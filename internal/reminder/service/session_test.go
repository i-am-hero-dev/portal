package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/service"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// tenantSessions is a session lookup that, like the real storage, only
// finds sessions of the tenant in the context.
type tenantSessions map[string]map[string]*eventmodel.Session

func (t tenantSessions) FindSession(ctx context.Context, id string) (*eventmodel.Session, error) {
	if s, ok := t[tenant.Get(ctx)][id]; ok {
		return s, nil
	}
	return nil, agentevent.ErrSessionNotFound
}

func sessionSetup(t *testing.T) (*memStoreRig, string, context.Context) {
	t.Helper()
	sched := &fakeScheduler{}
	svc, store, taskID, ctx := setup(t, sched)
	svc.WithSessions(tenantSessions{
		"u1": {"s1": {SessionID: "s1", Title: "import worker", Name: "auto", Cwd: "/work/import", Machine: "mac"}},
		"u2": {"s2": {SessionID: "s2"}},
	})
	return &memStoreRig{svc: svc, store: store, sched: sched}, taskID, ctx
}

type memStoreRig struct {
	svc   *service.Service
	store *memStore
	sched *fakeScheduler
}

func TestCreateSession_StoresSelectorAndSchedules(t *testing.T) {
	rig, taskID, ctx := sessionSetup(t)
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
	assert.Equal(t, 1, rig.sched.upserts)
}

func TestCreateSession_OtherTenantsSessionIsNotFound(t *testing.T) {
	rig, taskID, ctx := sessionSetup(t)
	at := utc.Now().Add(time.Hour)
	_, err := rig.svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s2", At: &at, Message: "hi"})
	require.ErrorIs(t, err, reminder.ErrSessionNotFound)
	assert.Empty(t, rig.store.items)
	assert.Zero(t, rig.sched.upserts)
}

func TestCreateSession_Validation(t *testing.T) {
	rig, taskID, ctx := sessionSetup(t)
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
	r, err := rig.svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s1", Cron: " 0  2 * * * ", Message: "hi"})
	require.NoError(t, err)
	assert.Equal(t, "0 2 * * *", r.Cron)
	assert.False(t, r.IsOneTime())
}

func TestCreateSession_OffWithoutSessions(t *testing.T) {
	svc, _, taskID, ctx := setup(t, &fakeScheduler{})
	at := utc.Now().Add(time.Hour)
	_, err := svc.Create(ctx, &reminder.CreateInput{TaskID: taskID, Channel: "session", SessionID: "s1", At: &at, Message: "hi"})
	require.ErrorIs(t, err, reminder.ErrSessionsOff)
}
