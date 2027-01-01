package service_test

import (
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	runmodel "iamhero.dev/internal/runner/model"
)

// refused is a look of h1 up to its refusal by the budget with why.
func (r *rig) refused(why string) {
	r.free(nil, "h1")
	r.mayRun(errors.New(why))
	r.get(nil)
	r.owned(false)
}

// ownedBy is a look that finds the made lane of the run of r.run for its head.
func (r *rig) ownedBy() {
	l := r.lane(model.Made)
	r.get(l)
	r.watches(l, runmodel.RunQueued)
}

// Another look wins the lane for the same head after this one read it as free and before it
// reads the task as busy: at the start of the look, and after a refusal. Both get one run.
func TestAdmit_BusyIsTheRunOfThisHead(t *testing.T) {
	for name, set := range map[string]func(*rig){
		"at the start":    func(r *rig) { r.get(nil) },
		"after a refusal": func(r *rig) { r.free(nil, "h1"); r.mayRun(errors.New("paused")); r.get(nil) },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			set(r)
			r.owned(true)
			r.ownedBy()
			got, err := r.svc.Admit(r.ctx, r.ask("h1"))
			require.NoError(t, err)
			assert.Equal(t, r.run, got)
		})
	}
}

// A refused look has read everything as free; another look reserves and queues its run
// before the refusal is written: the refused one gets that run and sends nothing back.
func TestRefusal_AnotherLookWonTheLane(t *testing.T) {
	r := newRig(t)
	r.refused("paused")
	r.refuse(&model.Lane{}, false)
	r.ownedBy()
	got, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, r.run, got)
}

// The refusal owns the lane while it sends the task back: a look that comes meanwhile
// gets no run, though the budget would give one now.
func TestRefusal_ALookDuringTheHandOver(t *testing.T) {
	r := newRig(t)
	l := &model.Lane{}
	r.refused("paused")
	r.refuse(l, true)
	r.handOver(l, 1, "", r.read(r.review()), r.current(at("h1")), r.sendBack(l, 1, "h1", nil, nil).Run(then(func() {
		r.get(l)
		r.lease(l, 0, false)
		_, err := r.svc.Admit(r.ctx, r.ask("h1"))
		assert.ErrorIs(t, err, repair.ErrEnded)
	})))
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrRefused)
}

// The first try of the refusal's hand-over fails. The sweep's try still says why the head
// got no run.
func TestRefusal_TheReasonSurvivesACrash(t *testing.T) {
	r := newRig(t)
	l := &model.Lane{}
	r.refused("the day budget is used up")
	r.refuse(l, true)
	r.failsToSend(l)
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, errDown)
	r.now = r.now.Add(2 * time.Minute)
	var why error
	r.handOver(l, 2, "", r.read(r.review()), r.current(at("h1")), r.sendBack(l, 2, "h1", &why, nil))
	r.sweep(l)
	assert.ErrorContains(t, why, "the day budget is used up")
}
