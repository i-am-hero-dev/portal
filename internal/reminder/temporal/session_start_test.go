package temporal

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/reminder/model"
	"iamhero.dev/internal/reminder/temporal/mocks"
	"iamhero.dev/internal/runner"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func startRig(t *testing.T, optIn bool) (*sessionRig, *mocks.SessionStarter) {
	t.Helper()
	r := oneTimeReminder(utc.Now())
	r.StartIfNone, r.StartBy = optIn, "u1"
	rig, st := newRig(t, r), mocks.NewSessionStarter(t)
	rig.acts.WithStarter(st)
	return rig, st
}

// started answers whether the message has its run already.
func started(st *mocks.SessionStarter, rig *sessionRig, ok bool) {
	st.EXPECT().Started(inTenant("u1"), "u1", rig.r.ID).Return("mac", ok, nil).Once()
}

// starts expects one start of the message on the computer and folder of its session.
func starts(st *mocks.SessionStarter, rig *sessionRig, err error) {
	st.EXPECT().Start(inTenant("u1"), rig.task, &runner.ScheduledStartInput{
		ID: rig.r.ID, Machine: "mac", Folder: "/work/import", Person: "u1",
		Prompt: "Scheduled by iamhero for DEMO-7 Nightly import:\nrun the nightly import",
	}).Return("mac", err).Once()
}

func TestStart_NoLiveSession(t *testing.T) {
	rig, st := startRig(t, true)
	rig.lists()
	rig.records(nil)
	rig.disables()
	started(st, rig, false)
	starts(st, rig, nil)
	rig.fire(t)
	rig.stored()
	rig.fire(t) // one message, one start
	assert.Equal(t, "start requested: on mac", rig.status)
	assert.Equal(t, 1, rig.disabled)
}

func TestStart_OnlyWhenAskedAndNeeded(t *testing.T) {
	rig, _ := startRig(t, false)
	rig.lists()
	rig.records(nil)
	rig.disables()
	rig.fire(t) // not asked for: the starter expects no call
	assert.Contains(t, rig.status, model.StatusSkippedNoSession)

	rig, st := startRig(t, true)
	rig.lists(liveSession("s-old", "", "", rig.now))
	rig.records(nil)
	rig.disables()
	started(st, rig, false)
	rig.sends("s-old", nil) // a live session takes the message: no Start is expected
	rig.fire(t)

	rig, st = startRig(t, true)
	rig.lists(liveSession("s-old", "", "", rig.now))
	rig.records(nil)
	rig.disables()
	started(st, rig, false)
	rig.sends("s-old", agentmsg.NoChannelError("s-old"))
	starts(st, rig, nil) // the session closed just before the send
	rig.fire(t)
}

func TestStart_RefusedSaysWhy(t *testing.T) {
	rig, st := startRig(t, true)
	rig.lists()
	rig.records(nil)
	rig.disables()
	started(st, rig, false)
	starts(st, rig, errx.Conflict("no runner is online on mac"))
	started(st, rig, false) // nobody else has started it meanwhile
	rig.fire(t)
	assert.Equal(t, "skipped: no live session, none started: no runner is online on mac", rig.status)
	assert.Equal(t, 1, rig.disabled)
}

// A refusal after which another delivery turns out to have started the message.
func TestStart_RefusedBecauseAnotherDeliveryStartedIt(t *testing.T) {
	rig, st := startRig(t, true)
	rig.lists()
	rig.records(nil)
	rig.disables()
	started(st, rig, false)
	starts(st, rig, errx.Forbidden("no agent runs left today"))
	started(st, rig, true)
	rig.fire(t)
	assert.Equal(t, "start requested: on mac", rig.status)
}

// A start whose result was not recorded is retried: by then the new session is
// live in that folder and must not get the text again.
func TestStart_RetryAfterALostRecord(t *testing.T) {
	rig, st := startRig(t, true)
	rig.lists().Once() // the first delivery finds nobody
	// The retry could find the new session; no send is expected.
	rig.lists(liveSession("s-new", "", "/work/import", rig.now)).Maybe()
	rig.records(errors.New("mongo down"))
	rig.records(nil)
	rig.disables()
	started(st, rig, false)
	starts(st, rig, nil)
	in := FireInput{ReminderID: rig.r.ID.Hex(), TenantID: "u1"}
	require.Error(t, rig.acts.Deliver(context.Background(), in))
	started(st, rig, true)
	rig.fire(t)
	rig.dir.AssertNumberOfCalls(t, "RecentSessions", 1) // the retry ends before the lookup
	assert.Equal(t, "start requested: on mac", rig.status)
}

func TestStart_DatabaseErrorIsRetried(t *testing.T) {
	rig, st := startRig(t, true)
	rig.lists()
	started(st, rig, false)
	starts(st, rig, errors.New("mongo down"))
	// Neither a record nor a disable is expected: still armed for the retry.
	require.Error(t, rig.acts.Deliver(context.Background(), FireInput{ReminderID: rig.r.ID.Hex(), TenantID: "u1"}))
}
