package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator"
	taskmodel "iamhero.dev/internal/task/model"
)

// A back and a task to start that wait for their earlier message: whatever the sessions are,
// none is reserved, nothing is written, and the next look is a minute later.
func TestHand_PendingTasksHaveNoSchedulingEffects(t *testing.T) {
	for name, sessions := range map[string]func(r *handRig){
		"free":        func(r *handRig) { r.sees("one") },
		"busy":        func(r *handRig) { r.sees() },
		"unavailable": func(r *handRig) { r.seesAble(nil) },
		"lookup fails": func(r *handRig) {
			r.seesNoFree()
		},
		"refusing": func(r *handRig) {
			r.paused["one"] = true
			r.sees("one")
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			r.back("DEMO-81", taskmodel.PriorityMedium, "")
			r.startable("DEMO-82", taskmodel.PriorityMedium)
			r.held = orchestrator.ErrTakenMeanwhile.Wrap(orchestrator.ErrPending)
			sessions(r) // the work: the backs are dropped before any session is read

			next := r.look()

			assert.Empty(t, r.reserved)
			assert.Empty(t, r.said)
			assert.Empty(t, r.takers())
			assert.Equal(t, time.Minute, next.At.Sub(r.now))
		})
	}
}

// The message cannot be looked for: nothing is written on the back, the card says it waits.
func TestHandBacks_MessageNotLookedFor(t *testing.T) {
	r := newHand(t, "one")
	r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.held = errStore // and no session is read: the look ends with the backs

	next := r.look()

	assert.Empty(t, r.reserved)
	assert.Empty(t, r.said)
	assert.Contains(t, r.kept, backsWait)
	assert.Equal(t, time.Minute, next.At.Sub(r.now))
}

// The back is read again after another write and waits for a message by then.
func TestHandBacks_PendingAfterTheReread(t *testing.T) {
	r := newHand(t, "one")
	r.back("DEMO-81", taskmodel.PriorityMedium, "")
	r.give = func(context.Context, *orchestrator.HandOut) error {
		r.held = orchestrator.ErrTakenMeanwhile.Wrap(orchestrator.ErrPending)
		return orchestrator.ErrTakenMeanwhile
	}
	r.sees("one") // the backs
	r.sees("one") // the work, none to start

	next := r.look()

	assert.Len(t, r.reserved, 1, "the one try before the change")
	assert.Empty(t, r.said)
	assert.Equal(t, time.Minute, next.At.Sub(r.now))
}

// Approved work goes out in a pass of its own, which drops a waiting task the same way.
func TestHand_ApprovedPendingWorkIsDueAgain(t *testing.T) {
	r := newHand(t, "one")
	approved := r.startable("DEMO-83", taskmodel.PriorityMedium)
	r.steps[approved.ID], r.pulls = orchestrator.StepApproved, 1
	r.held = orchestrator.ErrTakenMeanwhile.Wrap(orchestrator.ErrPending)
	r.sees("one")
	r.sees("one") // the pass of the other work

	next := r.look()

	assert.Empty(t, r.takers())
	assert.Equal(t, time.Minute, next.At.Sub(r.now))
}
