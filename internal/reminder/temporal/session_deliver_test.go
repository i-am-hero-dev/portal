package temporal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/reminder"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/sender"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// liveStore keeps the reminder like Mongo does: a run and a disable change
// the stored document, so a second firing sees them.
type liveStore struct {
	reminder.Storage
	r *model.Reminder
}

func (s *liveStore) FindByID(context.Context, bson.ObjectID) (*model.Reminder, error) {
	cp := *s.r
	return &cp, nil
}

func (s *liveStore) RecordRun(_ context.Context, _ bson.ObjectID, at time.Time, status string, _ bool) error {
	s.r.LastRunAt, s.r.LastStatus = &at, status
	return nil
}

func (s *liveStore) Disable(context.Context, bson.ObjectID) error {
	s.r.Enabled = false
	return nil
}

// failingRecord loses the result of every run, like a Mongo outage right after the send.
type failingRecord struct{ *liveStore }

func (failingRecord) RecordRun(context.Context, bson.ObjectID, time.Time, string, bool) error {
	return errors.New("mongo down")
}

type fakeDir struct{ sessions []eventmodel.Session }

func (f *fakeDir) RecentSessions(context.Context, time.Time, int) ([]eventmodel.Session, error) {
	return f.sessions, nil
}

type sent struct{ sessionID, text, by string }

type fakeSend struct {
	got []sent
	err error
}

func (f *fakeSend) SendToSession(_ context.Context, id, text, by string) (*agentmsg.Message, error) {
	if f.err != nil {
		return nil, f.err
	}
	f.got = append(f.got, sent{id, text, by})
	return &agentmsg.Message{}, nil
}

func liveSession(id, name, cwd string, seen time.Time) eventmodel.Session {
	return eventmodel.Session{SessionID: id, Name: name, Cwd: cwd, Machine: "mac", ChannelSeenAt: &seen}
}

type sessionRig struct {
	store *liveStore
	dir   *fakeDir
	send  *fakeSend
	acts  *Activities
	now   time.Time
}

func newRig(t *testing.T, r *model.Reminder) *sessionRig {
	t.Helper()
	rig := &sessionRig{store: &liveStore{r: r}, dir: &fakeDir{}, send: &fakeSend{}, now: utc.Now()}
	tk := &taskmodel.Task{ID: r.TaskID, Key: "HERO-7", Title: "Nightly import", Status: "todo"}
	rig.acts = NewActivities(rig.store, &oneTask{t: tk}, sender.New(&fakeEmail{}, "https://iamhero.dev"), zap.NewNop()).
		WithSessions(rig.dir, rig.send).WithClock(func() time.Time { return rig.now })
	return rig
}

func (g *sessionRig) fire(t *testing.T) {
	t.Helper()
	require.NoError(t, g.acts.Deliver(context.Background(), FireInput{ReminderID: g.store.r.ID.Hex(), TenantID: "u1"}))
}

func oneTimeReminder(at time.Time) *model.Reminder {
	return &model.Reminder{
		ID: bson.NewObjectID(), TaskID: bson.NewObjectID(), Channel: model.ChannelSession, Enabled: true, At: &at,
		SessionID: "s-old", SessionName: "import worker", Cwd: "/work/import", Machine: "mac", Message: "run the nightly import",
	}
}

func TestDeliverSession_SendsToLiveSession(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.dir.sessions = []eventmodel.Session{liveSession("s-old", "import worker", "/work/import", now)}
	rig.fire(t)

	require.Len(t, rig.send.got, 1)
	assert.Equal(t, "s-old", rig.send.got[0].sessionID)
	assert.Equal(t, "iamhero scheduler", rig.send.got[0].by)
	assert.Equal(t, "Scheduled by iamhero for HERO-7 Nightly import:\nrun the nightly import", rig.send.got[0].text)
	assert.Equal(t, "sent to s-old (by id)", rig.store.r.LastStatus, "the status names the session that got it")
}

func TestDeliverSession_OfflineIsSkippedNotQueued(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	stale := now.Add(-time.Hour) // channel not polled for an hour
	rig.dir.sessions = []eventmodel.Session{liveSession("s-old", "import worker", "/work/import", stale)}
	rig.fire(t)

	assert.Empty(t, rig.send.got, "nothing queued")
	assert.Contains(t, rig.store.r.LastStatus, model.StatusSkippedNoSession)
	assert.Contains(t, rig.store.r.LastStatus, "id, name, cwd+machine", "what was tried is recorded")
	assert.False(t, rig.store.r.Enabled, "one-time reminder is off after its run")
}

func TestDeliverSession_OneTimeDoesNotFireAgain(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.dir.sessions = []eventmodel.Session{liveSession("s-old", "import worker", "/work/import", now)}
	rig.fire(t)
	rig.fire(t) // a retry or a re-created schedule

	assert.Len(t, rig.send.got, 1)
	assert.False(t, rig.store.r.Enabled)
	assert.Equal(t, "sent to s-old (by id)", rig.store.r.LastStatus, "the second firing leaves the result alone")
}

func TestDeliverSession_FollowsNameThenFolder(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	// Restarted session: a new id, same name. An older one with the same name wins less.
	rig.dir.sessions = []eventmodel.Session{
		liveSession("s-new", "import worker", "/elsewhere", now),
		liveSession("s-older", "import worker", "/elsewhere", now.Add(-10*time.Second)),
		liveSession("s-other", "something else", "/work/import", now),
	}
	rig.fire(t)
	require.Len(t, rig.send.got, 1)
	assert.Equal(t, "s-new", rig.send.got[0].sessionID, "same name, most recently seen")

	// Renamed session: found by folder and machine.
	rig = newRig(t, oneTimeReminder(now))
	rig.dir.sessions = []eventmodel.Session{liveSession("s-renamed", "other topic", "/work/import", now)}
	rig.fire(t)
	require.Len(t, rig.send.got, 1)
	assert.Equal(t, "s-renamed", rig.send.got[0].sessionID)
}

func TestDeliverSession_MissedWhenSchedulerWasDown(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now.Add(-2*time.Hour)))
	rig.dir.sessions = []eventmodel.Session{liveSession("s-old", "import worker", "/work/import", now)}
	rig.fire(t)

	assert.Empty(t, rig.send.got)
	assert.Equal(t, model.StatusMissed, rig.store.r.LastStatus)
	assert.False(t, rig.store.r.Enabled)
}

func TestDeliverSession_ChannelClosedBetweenLookupAndSend(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.dir.sessions = []eventmodel.Session{liveSession("s-old", "import worker", "/work/import", now)}
	rig.send.err = agentmsg.NoChannelError("s-old")
	rig.fire(t)
	assert.Contains(t, rig.store.r.LastStatus, model.StatusSkippedNoSession)
}

func TestDeliverSession_OtherSendErrorIsRetried(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.dir.sessions = []eventmodel.Session{liveSession("s-old", "import worker", "/work/import", now)}
	rig.send.err = errors.New("mongo down")
	err := rig.acts.Deliver(context.Background(), FireInput{ReminderID: rig.store.r.ID.Hex(), TenantID: "u1"})
	require.Error(t, err, "Temporal retries")
	assert.True(t, rig.store.r.Enabled, "still armed for the retry")
}

func TestSessionText_StaysWithinLimit(t *testing.T) {
	tk := &taskmodel.Task{Key: "HERO-7", Title: strings.Repeat("t", 300)}
	got := sessionText(tk, strings.Repeat("x", agentmsg.MaxDirectText))
	assert.LessOrEqual(t, len([]rune(got)), agentmsg.MaxDirectText)
	assert.True(t, strings.HasSuffix(got, "…"))
}

// The send cannot be undone, so a failure to record it must not make Temporal
// retry the activity (which would send the message twice).
func TestDeliverSession_RecordFailureAfterSendIsNotRetried(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.dir.sessions = []eventmodel.Session{liveSession("s-old", "import worker", "/work/import", now)}
	rig.acts.reminders = failingRecord{rig.store}
	require.NoError(t, rig.acts.Deliver(context.Background(), FireInput{ReminderID: rig.store.r.ID.Hex(), TenantID: "u1"}))
	assert.Len(t, rig.send.got, 1)
}
