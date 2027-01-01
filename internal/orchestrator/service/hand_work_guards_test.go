package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// Something changes between the reads of a look and the write, or between the write and the
// message: the checks of the look refuse, and nothing is given.
func TestHandWork_ChangedRightBeforeOrAfterTheWrite(t *testing.T) {
	for name, checks := range map[string]func(r *handRig, k *taskmodel.Task){
		"the session got work meanwhile": func(r *handRig, _ *taskmodel.Task) {
			r.able("one", "one")
			r.freeBut("one", bson.ObjectID{})
		},
		"a limit after the read": func(r *handRig, _ *taskmodel.Task) { r.able("one") },
		"deferred or asked before writing": func(r *handRig, k *taskmodel.Task) {
			r.notReady[k.ID] = true
			r.fits("one", bson.ObjectID{})
		},
		"another task before the message": func(r *handRig, k *taskmodel.Task) {
			r.fits("one", bson.ObjectID{})
			r.able("one", "one")
			r.freeBut("one", k.ID)
		},
		"a block before the message": func(r *handRig, k *taskmodel.Task) {
			r.between = func(string) { r.notReady[k.ID] = true }
			r.gives("one", k)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			k := r.startable("DEMO-90", taskmodel.PriorityMedium)
			r.sees("one")
			checks(r, k)
			r.look()
			assert.Empty(t, r.given)
		})
	}
}

// The write lost the race: the next task gets the session, and that is no error.
func TestHandWork_TakenRightBeforeTheWrite(t *testing.T) {
	r := newHand(t, "one")
	r.startable("DEMO-90", taskmodel.PriorityHigh)
	low := r.startable("DEMO-91", taskmodel.PriorityLow)
	r.sees("one")
	r.gives("one", low)
	r.give = func(_ context.Context, h *orchestrator.HandOut) error {
		if h.Task.Key == "DEMO-90" {
			return orchestrator.ErrTakenMeanwhile
		}
		return nil
	}
	next := r.look()
	assert.Equal(t, []string{"one:DEMO-91"}, r.takers())
	r.soon(next, time.Hour)
	assert.Greater(t, next.At.Sub(r.now), time.Minute, "no retry")
}

func TestHandWork_TheSessionIsReservedElsewhere(t *testing.T) {
	r := newHand(t, "one")
	r.elsewhere["one"] = true
	r.startable("DEMO-90", taskmodel.PriorityMedium)
	r.sees("one")
	r.look()
	assert.Equal(t, []string{"one"}, r.reserved)
	assert.Empty(t, r.given)
}

// The message is lost by an error: the next look comes soon and sends it, without giving the
// task again.
func TestHandWork_ALostMessageIsSentOnce(t *testing.T) {
	r := newHand(t, "one")
	r.startable("DEMO-90", taskmodel.PriorityMedium)
	r.give = func(context.Context, *orchestrator.HandOut) error { return errStore }
	r.sees("one")
	r.soon(r.look(), time.Minute)

	r.give, r.work = nil, nil
	k := r.lost("DEMO-90", taskmodel.PriorityMedium, "one")
	r.fits("one", k.ID)
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-90"}, r.sent)
	assert.Empty(t, r.given)
}

// The check of a lost message says no: Send gets ErrTakenMeanwhile, by which it takes the
// assignment back.
func TestHandWork_ALostMessageThatNoLongerFits(t *testing.T) {
	for name, answers := range map[string]func(r *handRig, k *taskmodel.Task){
		"the session is busy at the retry": func(r *handRig, k *taskmodel.Task) {
			r.able("one", "one")
			r.freeBut("one", k.ID)
			r.sees()
		},
		"its session waits for a limit": func(r *handRig, _ *taskmodel.Task) {
			r.able("one")
			r.seesAble(nil)
		},
		"a question, a date, a dependency": func(r *handRig, k *taskmodel.Task) {
			r.notReady[k.ID] = true
			r.fits("one", k.ID)
			r.sees("one")
		},
		"a low one while a critical waits": func(r *handRig, _ *taskmodel.Task) {
			r.critical = true
			r.sees("one")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			answers(r, r.lost("DEMO-91", taskmodel.PriorityLow, "one"))
			var said error
			r.send = func(ctx context.Context, u *orchestrator.UnheldBack) error {
				said = u.Recheck(ctx, u.Task)
				return said
			}
			next := r.look()
			require.ErrorIs(t, said, orchestrator.ErrTakenMeanwhile)
			assert.Empty(t, r.sent)
			r.soon(next, time.Hour)
		})
	}
}

// The session cannot be read at the retry: that is no refusal, so the assignment stays, and
// the next look comes soon.
func TestHandWork_ARetryThatCannotReadKeepsTheAssignment(t *testing.T) {
	r := newHand(t, "one")
	k := r.lost("DEMO-90", taskmodel.PriorityMedium, "one")
	r.able("one", "one")
	r.events.EXPECT().FreeBut(mock.Anything, []string{"one"}, k.ID, r.now).Return(nil, errStore).Once()
	r.seesNoFree()
	var said error
	r.send = func(ctx context.Context, u *orchestrator.UnheldBack) error {
		said = u.Recheck(ctx, u.Task)
		return said
	}
	next := r.look()
	require.ErrorIs(t, said, errStore)
	assert.NotErrorIs(t, said, orchestrator.ErrTakenMeanwhile)
	r.soon(next, time.Minute)
}
