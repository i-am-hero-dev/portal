package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
)

// The run of h1 ends after a push to h2, and auto-merge judges h2 at once inside Look: the
// task is free by then, so h2 gets its run instead of waiting for nobody.
func TestHandoff_NewHeadIsAdmittedInsideLook(t *testing.T) {
	r := newRig(t)
	l := r.lane(model.Made)
	var second *model.Lane
	r.ended(l)
	finish := r.handOver(l, 1, "h2", r.read(r.review()), r.current(at("h2")))
	judge := r.look("h2", nil).Run(then(func() {
		second, _ = r.admitsAt(r.lane(model.Done), "h2")
		_, err := r.svc.Admit(r.ctx, r.ask("h2"))
		require.NoError(t, err)
	}))
	mock.InOrder(finish, judge, r.looked(l, "h2"))
	require.NoError(t, r.svc.Ended(r.ctx, alice, r.run))
	assert.Equal(t, "h2", second.Head)
	assert.Equal(t, model.Made, second.Phase)
}

// Another pull request of the task is refused by the budget while a run holds the task: it
// waits (ErrBusy), it does not claim a hand-over that never ran.
func TestAdmit_RefusalBehindAnotherRunWaits(t *testing.T) {
	r := newRig(t)
	other := r.ask("h1")
	other.Repo = "acme/blog"
	blog := func() { r.lanes.EXPECT().Get(anyCtx, alice, "acme/blog", 7).Return(nil, repair.ErrNotFound).Once() }
	blog()
	r.owned(false)
	r.read(r.review())
	r.current(at("h1"))
	r.mayRun(errors.New("paused")).Run(then(func() {
		r.admits()
		blog()
		r.owned(true)
		blog()
	}))
	_, err := r.svc.Admit(r.ctx, other)
	require.ErrorIs(t, err, repair.ErrBusy)
}

// A late look at a head the pull request has left gets no run.
func TestAdmit_OldHeadGetsNoRun(t *testing.T) {
	r := newRig(t)
	r.free(nil, "h2")
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrEnded)
}
