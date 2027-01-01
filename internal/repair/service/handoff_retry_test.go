package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair/model"
)

var errDown = errors.New("github is down")

// failsToSend is a hand-over whose send-back of h1 fails in the first try.
func (r *rig) failsToSend(l *model.Lane) {
	r.attempt(l, 1, true, r.read(r.review()), r.current(at("h1")), r.sendBack(l, 1, "h1", nil, errDown))
}

// A crash after ending, before the hand-over: the next sweeps hand over once.
func TestHandoff_AfterCrash(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Ending)
	r.sendsBack(l, 1, "h1")
	r.sweep(l)
	r.sweep()
}

// A hand-over that fails stays to do: after its lease the next sweep does it.
func TestHandoff_FailedIsTriedAgain(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.ended(l)
	r.failsToSend(l) // no decision and no finish: the lane stays ending
	require.ErrorIs(t, r.svc.Ended(r.ctx, alice, r.run), errDown)
	l.Phase = model.Ending
	r.lease(l, 0, false) // the lease of the failed try still holds
	r.sweep(l)
	r.now = r.now.Add(2 * time.Minute)
	r.sendsBack(l, 2, "h1")
	r.sweep(l)
}

// A second sweep comes while the first one is handing over: one hand-over.
func TestHandoff_OneWinner(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	r.now = r.now.Add(model.Timeout)
	r.read(r.review()) // deleted?
	r.cancels(l)
	r.move(l, model.Ending, true, model.Made, model.Started)
	r.handOver(l, 1, "", r.read(r.review()), r.current(at("h1")),
		r.sendBack(l, 1, "h1", nil, nil).Run(then(func() { r.secondSweep() })))
	r.sweep(l)
}

// secondSweep finds the ending lane while another one holds the lease of its hand-over.
func (r *rig) secondSweep() {
	l := r.lane(model.Ending)
	r.lease(l, 0, false)
	r.sweep(l)
}

// A reservation dropped from reserved gives its run of the day back, once, though two
// sweeps run.
func TestDrop_GivesTheRunBackOnce(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Reserved)
	r.now = r.now.Add(model.Timeout)
	r.read(r.review()) // deleted?
	r.drops(l, false)
	r.handOver(l, 1, "", r.read(r.review()), r.current(at("h1")),
		r.sendBack(l, 1, "h1", nil, nil).Run(then(func() { r.secondSweep() })))
	r.sweep(l)
}
