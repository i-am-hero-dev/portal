package temporal

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/reminder/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

func oneTimeReminder(at time.Time) *model.Reminder {
	return &model.Reminder{
		ID: bson.NewObjectID(), TenantID: "u1", TaskID: bson.NewObjectID(), Channel: model.ChannelSession, Enabled: true, At: &at,
		SessionID: "s-old", SessionName: "import worker", Cwd: "/work/import", Machine: "mac", Message: "run the nightly import",
	}
}

func TestDeliverSession_SendsToLiveSession(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.lists(liveSession("s-old", "import worker", "/work/import", now))
	rig.records(nil)
	rig.disables()
	rig.send.EXPECT().SendToSession(inTenant("u1"), "s-old", "Scheduled by iamhero for DEMO-7 Nightly import:\nrun the nightly import", "iamhero scheduler").
		Return(&agentmsg.Message{}, nil).Once()
	rig.fire(t)

	assert.Equal(t, "sent to s-old (by id)", rig.status, "the status names the session that got it")
}

// In a shared tenant the session is looked for among its person's own.
func TestDeliverSession_LooksAmongTheOwnersSessions(t *testing.T) {
	r := oneTimeReminder(utc.Now())
	r.OwnerID = "alice"
	rig := newRig(t, r)
	var person string
	rig.dir.EXPECT().RecentSessions(inTenant("u1"), mock.Anything, agentevent.MaxRecentSessions).
		Run(func(ctx context.Context, _ time.Time, _ int) { person = actor.Owner(ctx) }).Return(nil, nil).Once()
	rig.records(nil)
	rig.disables()
	rig.fire(t)
	assert.Equal(t, "alice", person)
}

func TestDeliverSession_OfflineIsSkippedNotQueued(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	stale := now.Add(-time.Hour) // channel not polled for an hour
	rig.lists(liveSession("s-old", "import worker", "/work/import", stale))
	rig.records(nil)
	rig.disables()
	rig.fire(t) // no send is expected: nothing queued

	assert.Contains(t, rig.status, model.StatusSkippedNoSession)
	assert.Contains(t, rig.status, "id, name, cwd+machine", "what was tried is recorded")
	assert.Equal(t, 1, rig.disabled, "one-time reminder is off after its run")
}

func TestDeliverSession_OneTimeDoesNotFireAgain(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.lists(liveSession("s-old", "import worker", "/work/import", now))
	rig.records(nil)
	rig.disables()
	rig.sends("s-old", nil) // once
	rig.fire(t)
	rig.stored()
	rig.fire(t) // a retry or a re-created schedule

	assert.Equal(t, 1, rig.disabled)
	assert.Equal(t, "sent to s-old (by id)", rig.status, "the second firing leaves the result alone")
}

func TestDeliverSession_FollowsNameThenFolder(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	// Restarted session: a new id, same name. An older one with the same name wins less.
	rig.lists(
		liveSession("s-new", "import worker", "/elsewhere", now),
		liveSession("s-older", "import worker", "/elsewhere", now.Add(-10*time.Second)),
		liveSession("s-other", "something else", "/work/import", now),
	)
	rig.records(nil)
	rig.disables()
	rig.sends("s-new", nil) // same name, most recently seen
	rig.fire(t)

	// Renamed session: found by folder and machine.
	rig = newRig(t, oneTimeReminder(now))
	rig.lists(liveSession("s-renamed", "other topic", "/work/import", now))
	rig.records(nil)
	rig.disables()
	rig.sends("s-renamed", nil)
	rig.fire(t)
}

func TestDeliverSession_MissedWhenSchedulerWasDown(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now.Add(-2*time.Hour)))
	rig.records(nil)
	rig.disables()
	rig.fire(t) // neither a lookup nor a send is expected

	assert.Equal(t, model.StatusMissed, rig.status)
	assert.Equal(t, 1, rig.disabled)
}

func TestDeliverSession_ChannelClosedBetweenLookupAndSend(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.lists(liveSession("s-old", "import worker", "/work/import", now))
	rig.records(nil)
	rig.disables()
	rig.sends("s-old", agentmsg.NoChannelError("s-old"))
	rig.fire(t)
	assert.Contains(t, rig.status, model.StatusSkippedNoSession)
}

func TestDeliverSession_OtherSendErrorIsRetried(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.lists(liveSession("s-old", "import worker", "/work/import", now))
	rig.sends("s-old", errors.New("mongo down"))
	err := rig.acts.Deliver(context.Background(), FireInput{ReminderID: rig.r.ID.Hex(), TenantID: "u1"})
	require.Error(t, err, "Temporal retries")
	// Neither a record nor a disable is expected: still armed for the retry.
}

func TestSessionText_StaysWithinLimit(t *testing.T) {
	tk := &taskmodel.Task{Key: "DEMO-7", Title: strings.Repeat("t", 300)}
	got := sessionText(tk, strings.Repeat("x", agentmsg.MaxDirectText))
	assert.LessOrEqual(t, len([]rune(got)), agentmsg.MaxDirectText)
	assert.True(t, strings.HasSuffix(got, "…"))
}

// The send cannot be undone, so a failure to record it must not make Temporal
// retry the activity (which would send the message twice).
func TestDeliverSession_RecordFailureAfterSendIsNotRetried(t *testing.T) {
	now := utc.Now()
	rig := newRig(t, oneTimeReminder(now))
	rig.lists(liveSession("s-old", "import worker", "/work/import", now))
	rig.records(errors.New("mongo down"))
	rig.sends("s-old", nil)
	require.NoError(t, rig.acts.Deliver(context.Background(), FireInput{ReminderID: rig.r.ID.Hex(), TenantID: "u1"}))
}

// An agent's scheduled message goes by name or folder to whoever is live at
// its time; a session of another project is not taken.
func TestDeliverSession_ProjectOnly(t *testing.T) {
	r := oneTimeReminder(utc.Now())
	r.ProjectOnly = true
	rig := newRig(t, r)
	rig.lists(liveSession("s-film", "import worker", "/work/film", rig.now))
	rig.routes()
	rig.records(nil)
	rig.disables()
	rig.fire(t) // no send is expected
	assert.Contains(t, rig.status, model.StatusSkippedNoSession)

	r = oneTimeReminder(utc.Now())
	r.ProjectOnly = true
	rig = newRig(t, r)
	rig.lists(liveSession("s-film", "import worker", "/work/film", rig.now), liveSession("s-new", "other name", "/work/import", rig.now))
	rig.routes(eventmodel.Route{Kind: eventmodel.RouteCwdPrefix, Pattern: "/work/import"}) // the task's project
	rig.records(nil)
	rig.disables()
	rig.sends("s-new", nil)
	rig.fire(t)
}
