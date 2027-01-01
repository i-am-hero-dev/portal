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

func TestHandBacks_AssignedBeforeTheRun(t *testing.T) {
	r := newHand(t, "other", "author")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "author")
	low := r.back("DEMO-82", taskmodel.PriorityLow, "")
	r.sees("other", "author")
	r.gives("author", k.Task)
	r.gives("other", low.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"author:DEMO-81", "other:DEMO-82"}, r.takers(), "a free author comes before any other free session")
	assert.Empty(t, r.reasons(k.Task))
	assert.Equal(t, 1, r.went, "the run is asked about after the backs")
}

func TestHandBacks_AReasonThenAssigned(t *testing.T) {
	r := newHand(t, "one")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.seesAble(nil)
	r.seesAble(nil)
	next := r.look()
	assert.Equal(t, 15*time.Minute, next.At.Sub(r.now), "it looks again before the heartbeat")
	r.reason(k.Task, "No session for tasks")
	r.sees("one")
	r.gives("one", k.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"one:DEMO-81"}, r.takers())
}

// The write lost the race: the back is read again, and it is gone when somebody has it.
func TestHandBacks_SomebodyWasFaster(t *testing.T) {
	r := newHand(t, "one")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.give = func(context.Context, *orchestrator.HandOut) error {
		r.backs = nil // assigned, claimed, reviewed or handed over again
		return orchestrator.ErrTakenMeanwhile
	}
	r.sees("one")
	r.sees("one")
	r.look()
	assert.Empty(t, r.given)
	assert.Empty(t, r.reasons(k.Task), "somebody has it")
}

// The session gave the task away right before the write: nobody has it, so it says why, or
// goes to another one.
func TestHandBacks_RefusedAtTheSameMoment(t *testing.T) {
	for name, sessions := range map[string][]string{"alone": {"one"}, "with another": {"one", "two"}} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, sessions...)
			k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
			r.give = func(_ context.Context, h *orchestrator.HandOut) error {
				if h.SessionID != "one" {
					return nil
				}
				r.backs[0].Refused = []string{"one"}
				return orchestrator.ErrTakenMeanwhile
			}
			r.sees(sessions...)
			if len(sessions) > 1 {
				r.gives("two", k.Task)
			}
			r.sees()
			r.look()
			if len(sessions) == 1 {
				assert.Empty(t, r.given)
				r.reason(k.Task, "gave it away")
				return
			}
			assert.Equal(t, []string{"two:DEMO-81"}, r.takers())
			assert.Empty(t, r.reasons(k.Task))
		})
	}
}

// A task that changes under every try is left to the next look.
func TestHandBacks_ChangesWithoutEnd(t *testing.T) {
	r := newHand(t, "one")
	r.back("DEMO-81", taskmodel.PriorityMedium, "")
	tries := 0
	r.give = func(context.Context, *orchestrator.HandOut) error { tries++; return orchestrator.ErrTakenMeanwhile }
	r.sees("one")
	r.sees()
	next := r.look()
	assert.Equal(t, maxChanges+1, tries)
	r.soon(next, time.Minute)
}

func TestHandBacks_StoppedBeforeTheMessage(t *testing.T) {
	r := newHand(t, "one", "two")
	k := r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.give = func(context.Context, *orchestrator.HandOut) error { return errStore }
	r.sees("one", "two")
	r.sees("two")
	r.soon(r.look(), time.Minute)
	r.reason(k.Task, "because of an error on its side")

	a := r.cutOff(0, "one")
	r.give = nil
	r.sees("two")
	r.freeBut("one", k.Task.ID, "one")
	r.sees("two")
	r.look()
	assert.Equal(t, []string{"one:DEMO-81"}, r.sent, "the same assignment")
	assert.Empty(t, r.given)
	assert.Equal(t, a.ID, r.backs[0].Task.Assignment.ID)
}

func TestHandBacks_WhoRefused(t *testing.T) {
	r := newHand(t, "one", "two")
	high := r.back("DEMO-81", taskmodel.PriorityHigh, "")
	low := r.back("DEMO-82", taskmodel.PriorityLow, "")
	r.backs[0].Refused = []string{"one"}
	r.sees("one", "two")
	r.gives("two", high.Task)
	r.gives("one", low.Task)
	r.sees()
	r.look()
	assert.Equal(t, []string{"two:DEMO-81", "one:DEMO-82"}, r.takers())
}

// A paused project hands out nothing.
func TestHandBacks_Paused(t *testing.T) {
	r := newHand(t, "one")
	r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.set.Paused = true
	next := r.look()
	require.True(t, next.Over)
	assert.Empty(t, r.given)
}
