//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/endcause"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// assigned records an assignment to "one" and returns it with the id of its message, not stored.
func (r *sendRig) assigned(until time.Time, message bson.ObjectID) *taskmodel.Assignment {
	a := &taskmodel.Assignment{ID: bson.NewObjectID(), SessionID: "one", MessageID: message.Hex(), AssignedAt: utc.Now().Add(-time.Hour), ExpiresAt: until}
	r.change(r.task, bson.M{"assignment": a})
	return a
}

func (r *sendRig) read() *taskmodel.Task {
	got, err := r.tasks.FindByID(r.ctx, r.task.ID)
	require.NoError(r.t, err)
	return got
}

func (r *sendRig) give(session string) error {
	u := orchestrator.UnheldBack{Task: r.read(), Verdict: bson.NewObjectID(), Tries: map[string]int{}}
	return r.hands.Give(r.ctx, &orchestrator.HandOut{UnheldBack: &u, SessionID: session, For: time.Hour})
}

// A queued message holds its task after its assignment ran out or was refused, also after a
// claim that was released. Nothing is recorded or sent meanwhile.
func TestHandOut_HeldWhileTheMessageCanArrive(t *testing.T) {
	ends := map[string]string{"it ran out": "ran out", "it was refused": "was refused", "claimed and released": "ran out"}
	for name, end := range map[string]func(r *sendRig, a *taskmodel.Assignment){
		"it ran out": func(r *sendRig, _ *taskmodel.Assignment) {
			r.change(r.task, bson.M{"assignment.expiresAt": utc.Now().Add(-time.Second)})
		},
		"it was refused": func(r *sendRig, a *taskmodel.Assignment) {
			ok, err := r.tasks.RefuseAssignment(r.ctx, r.task.ID, a.ID, nil, utc.Now())
			require.NoError(r.t, err)
			require.True(r.t, ok)
		},
		"claimed and released": func(r *sendRig, _ *taskmodel.Assignment) {
			r.change(r.task, bson.M{"assignment.expiresAt": utc.Now().Add(-time.Second)})
			claim := &taskmodel.Claim{ActorID: "tok", ClaimedAt: utc.Now(), ExpiresAt: utc.Now().Add(time.Hour)}
			ok, err := r.tasks.SetClaim(r.ctx, r.task.ID, claim, utc.Now())
			require.NoError(r.t, err)
			require.True(r.t, ok)
			r.change(r.task, bson.M{"claim": nil})
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newSend(t, "one", "two")
			r.hands.Hold = endcause.Hold{Messages: r.messages}
			id := bson.NewObjectID()
			a := r.assigned(utc.Now().Add(time.Hour), id)
			_, err := r.hands.Messages.SendToSessionOnce(r.ctx, id, "one", "yours", "iamhero")
			require.NoError(t, err)
			end(r, a)

			require.ErrorIs(t, r.give("two"), orchestrator.ErrPending)
			may := r.hands.MayStart(r.ctx, r.read())
			require.ErrorIs(t, may, orchestrator.ErrPending)
			require.ErrorIs(t, may, orchestrator.ErrTakenMeanwhile)
			require.ErrorIs(t, may, task.ErrMessagePending)
			for _, part := range []string{`session one`, ends[name], "can arrive until "} {
				assert.ErrorContains(t, may, part)
			}
			assert.Zero(t, r.sent("two"))
			assert.False(t, r.read().Assignment.ActiveAt(utc.Now()), "nothing recorded")
		})
	}
}

// Refused before its message was stored: the barrier is there before the second assignment, so
// the first store fails when it lands late.
func TestHandOut_ALateFirstStoreFails(t *testing.T) {
	r := newSend(t, "one", "two")
	id := bson.NewObjectID()
	a := r.assigned(utc.Now().Add(time.Hour), id)
	ok, err := r.tasks.RefuseAssignment(r.ctx, r.task.ID, a.ID, nil, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)

	require.NoError(t, r.give("two"))
	_, err = r.hands.Messages.SendToSessionOnce(r.ctx, id, "one", "yours", "iamhero")
	require.Error(t, err)
	assert.Zero(t, r.sent("one"))
	assert.Equal(t, 1, r.sent("two"))
}

// A resend that wakes after its assignment ran out stores nothing, however its id is made; a
// message that is no assignment's is stored under an old id as before.
func TestHandOut_NothingStoredForAnAssignmentThatRanOut(t *testing.T) {
	r := newSend(t, "one")
	old := bson.NewObjectIDFromTimestamp(utc.Now().Add(-48 * time.Hour))
	r.assigned(utc.Now().Add(-25*time.Hour), old)
	err := r.hands.Send(r.ctx, &orchestrator.UnheldBack{Task: r.read(), Unsent: true})
	require.ErrorIs(t, err, orchestrator.ErrTakenMeanwhile)
	_, err = r.messages.FindMessage(r.ctx, old)
	require.Error(t, err)

	_, err = r.hands.Messages.SendToSessionOnce(r.ctx, old, "one", "a reminder", "iamhero")
	require.NoError(t, err)
	assert.Equal(t, 1, r.sent("one"))
}

// A sender stores nothing under an id made more than a day ago, although the assignment reads
// as active to it, and its take-back leaves no record of the id either.
func TestHandOut_NothingStoredUnderAnOldID(t *testing.T) {
	r := newSend(t, "one")
	id := bson.NewObjectIDFromTimestamp(utc.Now().Add(-48 * time.Hour))
	r.assigned(utc.Now().Add(time.Hour), id)

	err := r.hands.Send(r.ctx, &orchestrator.UnheldBack{Task: r.read(), Unsent: true})

	require.ErrorIs(t, err, agentmsg.ErrSendTooLate)
	_, err = r.messages.FindMessage(r.ctx, id)
	require.Error(t, err, "no record at all")
}

// The reads that the hand-out chooses from carry the newest end, which the hold is read from.
func TestStartable_CarriesTheNewestEnd(t *testing.T) {
	r := newSend(t, "one")
	a := r.assigned(utc.Now().Add(time.Hour), bson.NewObjectID())
	ok, err := r.tasks.RefuseAssignment(r.ctx, r.task.ID, a.ID, nil, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)

	got, err := r.events.Startable(r.ctx, r.task.ProjectID, utc.Now())

	require.NoError(t, err)
	require.Len(t, got, 1)
	require.NotNil(t, got[0].LastAssignmentEnd)
}

// A verdict of some days ago: the id of the hand-out is made now, so the message is stored.
func TestHandOut_AnOldVerdictIsStillSent(t *testing.T) {
	r := newSend(t, "one")
	u := orchestrator.UnheldBack{Task: r.read(), Verdict: bson.NewObjectIDFromTimestamp(utc.Now().Add(-72 * time.Hour)), Tries: map[string]int{}}

	require.NoError(t, r.hands.Give(r.ctx, &orchestrator.HandOut{UnheldBack: &u, SessionID: "one", For: time.Hour}))

	assert.Equal(t, 1, r.sent("one"))
	id, err := bson.ObjectIDFromHex(r.read().Assignment.MessageID)
	require.NoError(t, err)
	assert.WithinDuration(t, utc.Now(), id.Timestamp(), time.Minute)
	stored, err := r.messages.FindMessage(r.ctx, id)
	require.NoError(t, err)
	assert.Equal(t, orchestrator.StepOf(id), stored.Step, "the tries of the step are counted by it")
}

// A refused back carries the end of its assignment, which the hold is read from.
func TestUnheldBacks_CarriesTheNewestEnd(t *testing.T) {
	r := newSend(t)
	k, _ := r.back("DEMO-82", "")
	a := r.given("one", utc.Now().Add(time.Hour))
	r.change(k, bson.M{"assignment": a})
	ok, err := r.tasks.RefuseAssignment(r.ctx, k.ID, a.ID, nil, utc.Now())
	require.NoError(t, err)
	require.True(t, ok)

	got := r.unheld("one", "two")["DEMO-82"]

	require.NotNil(t, got.Task)
	require.NotNil(t, got.Task.LastAssignmentEnd)
}
