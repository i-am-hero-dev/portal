package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// A run is told of a back once, so none starts before the back has somebody or a reason.
func TestHandBacks_NoRunBeforeItIsSettled(t *testing.T) {
	for name, set := range map[string]func(r *handRig, err error){
		"the backs are not read": func(r *handRig, err error) { r.backsErr = err },
		"neither assigned nor a reason": func(r *handRig, err error) {
			r.sayErr = err
			r.give = func(context.Context, *orchestrator.HandOut) error { return err }
			r.sees("one")
		},
		"no sessions read and no reason": func(r *handRig, err error) {
			r.sayErr = err
			r.seesNoFree()
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
			set(r, errStore)
			next := r.look()
			assert.Zero(t, r.went, "no run")
			assert.Equal(t, time.Minute, next.At.Sub(r.now))
			require.Len(t, r.kept, 1)
			assert.Contains(t, r.kept[0], "It tries again every minute")
			r.set.NotStarted = r.kept[0] // as the next look reads it
			assert.Empty(t, r.given)

			r.backsErr, r.sayErr, r.give = nil, nil, nil
			r.sees("one")
			r.gives("one", k.Task)
			r.sees()
			r.look()
			assert.Equal(t, []string{"one:DEMO-81"}, r.takers())
			assert.Equal(t, 1, r.went)
			require.Len(t, r.kept, 2)
			assert.Empty(t, r.kept[1])
		})
	}
}

// With a reason on the task the run starts: one task that cannot be handed out does not stop
// the project.
func TestHandBacks_AFailureIsAReason(t *testing.T) {
	for name, set := range map[string]func(r *handRig){
		"assign": func(r *handRig) {
			r.give = func(context.Context, *orchestrator.HandOut) error { return errStore }
			r.sees("one")
			r.sees()
		},
		"sessions": func(r *handRig) {
			r.seesNoFree()
			r.seesNoFree()
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
			set(r)
			next := r.look()
			assert.Equal(t, 1, r.went, "the run is asked about")
			r.reason(k.Task, "because of an error on its side")
			r.soon(next, time.Minute)
			r.give = nil
			r.sees("one")
			r.gives("one", k.Task)
			r.sees()
			r.look()
			assert.Equal(t, []string{"one:DEMO-81"}, r.takers())
		})
	}
}

// The time of a look ends; every back still has its reason.
func TestHandBacks_TheTimeIsOver(t *testing.T) {
	r := newHand(t, "one", "two")
	r.svc.cfg.HandBudget = 100 * time.Millisecond
	r.give = func(ctx context.Context, _ *orchestrator.HandOut) error {
		<-ctx.Done()
		return ctx.Err()
	}
	var all []*taskmodel.Task
	for _, key := range []string{"DEMO-81", "DEMO-82", "DEMO-83", "DEMO-84", "DEMO-85", "DEMO-86"} { // more than the time is for
		all = append(all, r.back(key, taskmodel.PriorityMedium, "").Task)
	}
	r.sees("one", "two")
	r.sees()
	r.look()
	for _, k := range all {
		assert.Len(t, r.reasons(k), 1, k.Key)
	}
}

// One message that never gets an answer does not keep the others from being sent.
func TestHandBacks_OneHangs(t *testing.T) {
	r := newHand(t, "one", "two")
	r.svc.cfg.HandBudget = 400 * time.Millisecond
	r.give = func(ctx context.Context, h *orchestrator.HandOut) error {
		if h.SessionID == "one" {
			<-ctx.Done()
			return ctx.Err()
		}
		return nil
	}
	first := r.back("DEMO-81", taskmodel.PriorityHigh, "")
	second := r.back("DEMO-82", taskmodel.PriorityMedium, "")
	r.sees("one", "two")
	r.gives("two", second.Task)
	r.sees()
	r.look()
	require.Len(t, r.reasons(first.Task), 1)
	assert.Equal(t, []string{"two:DEMO-82"}, r.takers())
}

// Its session waits for a usage limit now: the message is sent all the same.
func TestHandBacks_StoppedThenNobodyIsAble(t *testing.T) {
	r := newHand(t, "one")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.cutOff(0, "one")
	r.seesAble(nil)
	r.freeBut("one", k.Task.ID, "one")
	r.seesAble(nil)
	r.look()
	assert.Equal(t, []string{"one:DEMO-81"}, r.sent)
}

// What Send answers for a lost message decides who gets the back.
func TestHandBacks_StoppedThen(t *testing.T) {
	for name, c := range map[string]struct {
		send func(r *handRig) func(context.Context, *orchestrator.UnheldBack) error
		busy bool
	}{
		"refused": {send: func(*handRig) func(context.Context, *orchestrator.UnheldBack) error {
			return func(context.Context, *orchestrator.UnheldBack) error { return orchestrator.ErrNotReached }
		}},
		"given away": {send: func(r *handRig) func(context.Context, *orchestrator.UnheldBack) error {
			return func(context.Context, *orchestrator.UnheldBack) error {
				r.backs[0].Task.Assignment, r.backs[0].Unsent, r.backs[0].Refused = nil, false, []string{"one"}
				return orchestrator.ErrTakenMeanwhile
			}
		}},
		"busy": {busy: true, send: func(r *handRig) func(context.Context, *orchestrator.UnheldBack) error {
			return func(ctx context.Context, u *orchestrator.UnheldBack) error {
				err := u.Recheck(ctx, u.Task) // Send takes the assignment back on this refusal
				assert.ErrorIs(r.t, err, orchestrator.ErrTakenMeanwhile)
				r.backs[0].Task.Assignment, r.backs[0].Unsent = nil, false
				return err
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one", "two")
			k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
			r.cutOff(0, "one")
			r.send = c.send(r)
			if c.busy {
				r.sees("two")
				r.freeBut("one", k.Task.ID)
			} else {
				r.sees("one", "two")
			}
			r.gives("two", k.Task)
			r.sees()
			r.look()
			assert.Equal(t, []string{"two:DEMO-81"}, r.takers())
			assert.Empty(t, r.sent)
		})
	}
}

// The only session refuses the lost message, or every session refuses a new one: a reason.
func TestHandBacks_NobodyCanBeReached(t *testing.T) {
	for name, lost := range map[string]bool{"a new message": false, "a lost one": true} {
		t.Run(name, func(t *testing.T) {
			sessions := []string{"one", "two"}
			if lost {
				sessions = sessions[:1]
			}
			r := newHand(t, sessions...)
			k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
			if lost {
				r.cutOff(0, "one")
			}
			r.send = func(context.Context, *orchestrator.UnheldBack) error { return orchestrator.ErrNotReached }
			r.give = func(context.Context, *orchestrator.HandOut) error { return orchestrator.ErrNotReached }
			r.sees(sessions...)
			r.sees()
			r.look()
			assert.Empty(t, r.given)
			r.reason(k.Task, "cannot reach any of them")
		})
	}
}
