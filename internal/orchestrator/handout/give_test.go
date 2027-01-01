package handout_test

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

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

func TestHands_Give_WorkIsRecordedThenSent(t *testing.T) {
	r := newRig(t)
	r.records()
	got := r.sends(nil)
	o := r.work()
	require.NoError(t, r.hands.Give(r.ctx, o))

	require.Len(t, r.asked, 1)
	in := r.asked[0]
	assert.Equal(t, orchestrator.WorkNote, in.Note)
	assert.Equal(t, time.Hour, in.TTL)
	assert.Equal(t, taskmodel.StatusInProgress, in.When.Status)
	assert.Equal(t, o.RefusalsCount(), in.When.NotRefusedSince)
	require.NotNil(t, in.When.UpdatedAt, "work is written only while unchanged since it was read")
	assert.Equal(t, r.task.UpdatedAt, *in.When.UpdatedAt)
	require.Len(t, *got, 1)
	m := (*got)[0]
	assert.Equal(t, in.MessageID, m.id.Hex())
	assert.Equal(t, "one", m.session)
	assert.Equal(t, "iamhero", m.by)
	assert.False(t, m.settles)
	assert.Contains(t, m.text, "DEMO-90 is yours: it can be started and nobody has it")
}

func TestHands_Give_BackTexts(t *testing.T) {
	for name, c := range map[string]struct {
		author *model.Back
		want   string
	}{
		"to its author":    {&model.Back{SessionID: "one"}, "DEMO-90 is yours: a review sent your commit back"},
		"to another":       {&model.Back{SessionID: "two"}, "DEMO-90 is yours: a review sent it back"},
		"author not known": {nil, "DEMO-90 is yours: a review sent it back"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.records()
			got := r.sends(nil)
			o := r.work()
			o.Work, o.Author = false, c.author
			require.NoError(t, r.hands.Give(r.ctx, o))
			require.Len(t, *got, 1)
			assert.Contains(t, (*got)[0].text, c.want)
			assert.Equal(t, "came back from review", r.asked[0].Note)
			assert.Nil(t, r.asked[0].When.UpdatedAt)
		})
	}
}

// A write that is refused: somebody was faster, and nothing is sent.
func TestHands_Give_TheWriteIsRefused(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		taken bool
	}{
		"changed meanwhile": {task.ErrHandoffChanged, true},
		"the store is away": {errors.New("away"), false},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.writes.EXPECT().Assign(mock.Anything, mock.Anything, mock.Anything).Return(nil, c.err)
			err := r.hands.Give(r.ctx, r.work())
			require.ErrorIs(t, err, c.err)
			assert.Equal(t, c.taken, errors.Is(err, orchestrator.ErrTakenMeanwhile))
		})
	}
}

func TestHands_Give_TheCheckBeforeTheWriteStops(t *testing.T) {
	r := newRig(t)
	stop := errors.New("the session took other work")
	o := r.work()
	o.Check = func(context.Context, *taskmodel.Task) error { return stop }
	require.ErrorIs(t, r.hands.Give(r.ctx, o), stop)
}

func TestHands_Give_WorkThatSomebodyHasByNow(t *testing.T) {
	for name, change := range map[string]func(r *rig){
		"claimed":  func(r *rig) { r.task.Claim = &taskmodel.Claim{ActorID: "tok", ExpiresAt: utc.Now().Add(time.Hour)} },
		"assigned": func(r *rig) { r.assigned() },
		"moved":    func(r *rig) { r.task.Status = taskmodel.StatusReview },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			o := r.work()
			change(r)
			require.ErrorIs(t, r.hands.Give(r.ctx, o), orchestrator.ErrTakenMeanwhile)
		})
	}
}

// Between the write and the message something came in: nothing is sent, and the assignment is
// taken back unless somebody else has the task by now.
func TestHands_Give_ChangedBetweenTheWriteAndTheMessage(t *testing.T) {
	busy := errors.New("the session was given another task")
	for name, c := range map[string]struct {
		after   func(r *rig) error
		claimed bool
		want    error
	}{
		"another task of the session": {after: func(*rig) error { return busy }, want: busy},
		"a task it depends on opened": {after: func(*rig) error { return orchestrator.ErrTakenMeanwhile }, want: orchestrator.ErrTakenMeanwhile},
		"claimed":                     {claimed: true, want: orchestrator.ErrTakenMeanwhile},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.records()
			o := r.work()
			if c.claimed {
				write := o.Check
				o.Check = func(ctx context.Context, k *taskmodel.Task) error {
					r.task.Claim = &taskmodel.Claim{ActorID: "mallory", ExpiresAt: utc.Now().Add(time.Hour)}
					return write(ctx, k)
				}
			} else {
				o.After = func(context.Context, *taskmodel.Task) error { return c.after(r) }
				r.cancels(func() *taskmodel.Assignment { return r.task.Assignment })
			}
			require.ErrorIs(t, r.hands.Give(r.ctx, o), c.want)
		})
	}
}

// The assignment ended or went to another session while the message was stored: it is taken
// back, unless the session has it already.
func TestHands_Give_EndedWhileTheMessageIsStored(t *testing.T) {
	for name, c := range map[string]struct {
		end      func(r *rig)
		recalled bool
	}{
		"replaced, nobody took the message": {(*rig).replaced, true},
		"replaced, the session has it":      {(*rig).replaced, false},
		"withdrawn":                         {func(r *rig) { r.task.Assignment = nil }, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.records()
			got := r.sends(func() { c.end(r) })
			r.messages.EXPECT().Recall(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id bson.ObjectID) (bool, error) {
				assert.Equal(t, r.asked[0].MessageID, id.Hex())
				return c.recalled, nil
			})
			if c.recalled {
				r.writes.EXPECT().MarkRecalled(mock.Anything, r.task.ID, mock.Anything).Return(nil).Once()
			}
			err := r.hands.Give(r.ctx, r.work())
			if c.recalled {
				require.ErrorIs(t, err, orchestrator.ErrTakenMeanwhile)
			} else {
				require.NoError(t, err)
			}
			assert.Len(t, *got, 1)
		})
	}
}

// Every hand-out of one step to one session has a message of its own.
func TestHands_Give_TheSameSessionGetsAnotherMessage(t *testing.T) {
	r := newRig(t)
	r.records()
	got := r.sends(nil)
	for range 2 {
		require.NoError(t, r.hands.Give(r.ctx, r.work()))
		r.task.Assignment = nil
	}
	require.Len(t, *got, 2)
	first, second := (*got)[0].id, (*got)[1].id
	assert.NotEqual(t, first, second)
	assert.Equal(t, orchestrator.StepOf(first), orchestrator.StepOf(second), "of one step and session")
	assert.True(t, strings.HasPrefix((*got)[1].text, "DEMO-90"))
}
