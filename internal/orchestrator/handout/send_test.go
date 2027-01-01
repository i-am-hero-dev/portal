package handout_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// A lost message goes out under the id that the assignment has, however often it is sent, so
// it is stored once. No usage limit is asked about it: the limits mock expects no call.
func TestHands_Send_UnderTheIDOfTheAssignment(t *testing.T) {
	r := newRig(t)
	a := r.assigned()
	got := r.sends(nil)
	for range 2 {
		require.NoError(t, r.hands.Send(r.ctx, r.unsent()))
	}
	require.Len(t, *got, 2)
	for _, m := range *got {
		assert.Equal(t, a.MessageID, m.id.Hex())
		assert.Equal(t, "one", m.session)
	}
}

func TestHands_Send_TheAssignmentIsGone(t *testing.T) {
	for name, change := range map[string]func(r *rig){
		"given away": func(r *rig) { r.task.Assignment = nil },
		"replaced":   (*rig).replaced,
		"run out": func(r *rig) {
			over := *r.task.Assignment
			over.ExpiresAt = utc.Now().Add(-time.Second)
			r.task.Assignment = &over
		},
		"claimed": func(r *rig) { r.task.Claim = &taskmodel.Claim{ActorID: "tok", ExpiresAt: utc.Now().Add(time.Hour)} },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.assigned()
			u := r.unsent()
			change(r)
			require.ErrorIs(t, r.hands.Send(r.ctx, u), orchestrator.ErrTakenMeanwhile)
		})
	}
}

// A check that says no takes the assignment and its message back, also a message that another
// look stored meanwhile. A check that could not be made leaves both for the next try.
func TestHands_Send_TheRecheck(t *testing.T) {
	away := errors.New("the sessions cannot be read")
	for name, c := range map[string]struct {
		says  error
		taken bool
	}{
		"not to be started any more": {orchestrator.ErrTakenMeanwhile, true},
		"not read":                   {away, false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			a := r.assigned()
			u := r.unsent()
			u.Recheck = func(context.Context, *taskmodel.Task) error { return c.says }
			if c.taken {
				r.cancels(func() *taskmodel.Assignment { return a })
			}
			require.ErrorIs(t, r.hands.Send(r.ctx, u), c.says)
		})
	}
}

// The message cannot be stored.
func TestHands_Send_Fails(t *testing.T) {
	refused, away := errx.Conflict("no channel"), errors.New("the store went away")
	for name, c := range map[string]struct {
		send, find  error
		taken, sent bool
		want        error
	}{
		"the store is away, the assignment stays":    {send: away, find: errx.NotFound("none"), want: away},
		"the look for it fails, it stays":            {send: refused, find: away, want: away},
		"refused and not there: the assignment ends": {send: refused, find: errx.NotFound("none"), taken: true, want: orchestrator.ErrNotReached},
		"only the answer was lost":                   {send: refused, sent: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			a := r.assigned()
			r.messages.EXPECT().SendToSessionOnce(mock.Anything, mock.Anything, "one", mock.Anything, "iamhero").Return(nil, c.send)
			r.stored.EXPECT().FindMessage(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) (*agentmsg.Message, error) {
				assert.Equal(t, a.MessageID, id.Hex())
				return &agentmsg.Message{ID: id}, c.find
			})
			if c.taken {
				// GiveUp also takes the message that another look stored after FindMessage.
				r.cancels(func() *taskmodel.Assignment { return a })
			}
			err := r.hands.Send(r.ctx, r.unsent())
			if c.sent {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, c.want)
		})
	}
}
