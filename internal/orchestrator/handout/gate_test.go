package handout_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/handout/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/taskread"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

func (r *rig) gate() *mocks.Gate {
	g := mocks.NewGate(r.t)
	r.hands.Gate = g
	return g
}

// A text that was sent back goes out as the step to settle it, not as work.
func TestHands_Give_TheTextIsSettledFirst(t *testing.T) {
	r := newRig(t)
	reading := bson.NewObjectID()
	r.gate().EXPECT().ForSession(mock.Anything, mock.Anything, "one").Return(taskread.Pass{Settle: &reading}, nil)
	r.records()
	got := r.sends(nil)
	require.NoError(t, r.hands.Give(r.ctx, r.work()))
	require.NotNil(t, r.asked[0].Settle)
	assert.Equal(t, reading, *r.asked[0].Settle)
	require.Len(t, *got, 1)
	assert.True(t, (*got)[0].settles)
	assert.Contains(t, (*got)[0].text, "is its text, not the work")
}

// A text found ready goes out as work, and its first hand-out is recorded. A task that was
// worked on before has none to record.
func TestHands_Give_TheFirstHandOutIsRecorded(t *testing.T) {
	for name, worked := range map[string]bool{"first": false, "worked on before": true} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			if worked {
				r.task.FirstHandOut = &taskmodel.HandedOut{At: utc.Now()}
			}
			pass := taskread.Pass{Note: "read"}
			g := r.gate()
			g.EXPECT().ForSession(mock.Anything, mock.Anything, "one").Return(pass, nil)
			if !worked {
				g.EXPECT().HandedOut(mock.Anything, mock.Anything, pass).Return(nil).Once()
			}
			r.records()
			got := r.sends(nil)
			require.NoError(t, r.hands.Give(r.ctx, r.work()))
			assert.Len(t, *got, 1)
		})
	}
}

func TestHands_Give_TheGateSaysNo(t *testing.T) {
	for name, c := range map[string]struct{ gate, want error }{
		"nobody read the text":          {errx.Conflict("nobody has read its text yet"), orchestrator.ErrTakenMeanwhile},
		"the session is its own reader": {taskread.ErrOwnReader, orchestrator.ErrNotThisSession},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.gate().EXPECT().ForSession(mock.Anything, mock.Anything, "one").Return(taskread.Pass{}, c.gate)
			require.ErrorIs(t, r.hands.Give(r.ctx, r.work()), c.want)
		})
	}
}

func TestHands_MayStart(t *testing.T) {
	r := newRig(t)
	require.NoError(t, r.hands.MayStart(r.ctx, r.task), "without a gate nothing is held")
	g := r.gate()
	g.EXPECT().ForSession(mock.Anything, mock.Anything, "").Return(taskread.Pass{}, errx.Conflict("nobody has read its text yet")).Once()
	require.ErrorIs(t, r.hands.MayStart(r.ctx, r.task), orchestrator.ErrTakenMeanwhile)
	g.EXPECT().ForSession(mock.Anything, mock.Anything, "").Return(taskread.Pass{}, nil).Once()
	require.NoError(t, r.hands.MayStart(r.ctx, r.task))
	reading := bson.NewObjectID()
	g.EXPECT().ForSession(mock.Anything, mock.Anything, "").Return(taskread.Pass{Settle: &reading}, nil).Once()
	settle, err := r.hands.StartStep(r.ctx, r.task)
	require.NoError(t, err)
	assert.True(t, settle, "only the text of a task that was sent back goes out")
}

// The step went to another session between the last checks and the message: the session that
// lost it is told nothing. The messages mock expects no call.
func TestHands_Give_ReplacedBeforeTheMessage(t *testing.T) {
	r := newRig(t)
	r.gate().EXPECT().ForSession(mock.Anything, mock.Anything, "one").RunAndReturn(func(_ context.Context, k *taskmodel.Task, _ string) (taskread.Pass, error) {
		if k.Assignment != nil {
			r.replaced()
		}
		return taskread.Pass{}, nil
	})
	r.records()
	require.ErrorIs(t, r.hands.Give(r.ctx, r.work()), orchestrator.ErrTakenMeanwhile)
}

// Another answer about the text than the one the assignment was made for ends it, at the
// retry of a lost message too.
func TestHands_Send_TheTextAnswerChanged(t *testing.T) {
	reading := bson.NewObjectID()
	for name, c := range map[string]struct {
		pass taskread.Pass
		err  error
	}{
		"sent back now":    {pass: taskread.Pass{Settle: &reading}},
		"unread now":       {err: errx.Conflict("nobody has read its text yet")},
		"it is its reader": {err: taskread.ErrOwnReader},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			a := r.assigned()
			r.gate().EXPECT().ForSession(mock.Anything, mock.Anything, "one").Return(c.pass, c.err)
			r.cancels(func() *taskmodel.Assignment { return a })
			require.ErrorIs(t, r.hands.Send(r.ctx, r.unsent()), orchestrator.ErrTakenMeanwhile)
		})
	}
}

// Having read the text once keeps a session from the first hand-out only: its own back is not
// asked about. The gate mock expects no call.
func TestHands_Give_ABackAsksNoGate(t *testing.T) {
	r := newRig(t)
	r.gate()
	r.records()
	got := r.sends(nil)
	r.task.FirstHandOut = &taskmodel.HandedOut{At: utc.Now()} // a back was worked on before
	o := r.work()
	o.Work = false
	require.NoError(t, r.hands.Give(r.ctx, o))
	assert.Len(t, *got, 1)
}
