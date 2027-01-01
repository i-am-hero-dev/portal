package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
)

// losesToADoneRun is a look whose reservation another look won: that one's run is over by
// the time of the refusal, and the day has a run left, so the refusal does not win either.
func (r *rig) losesToADoneRun(done *model.Lane, head string, during ...func()) (lost, refused *model.Lane) {
	lost, refused = &model.Lane{}, &model.Lane{}
	r.free(done, head)
	r.mayRun(nil)
	r.reserve(lost, false, during...)
	r.get(done)
	r.owned(false)
	r.refuseUsedUp(refused, false)
	r.get(done)
	return lost, refused
}

// One run of two was used when the other look's run ended: the pull request has not used
// its runs up, so this look gets the second one.
func TestQuotaRefusal_TheOwnerEndedWithARunLeft(t *testing.T) {
	r := newRig(t)
	done := r.lane(model.Done)
	lost, _ := r.losesToADoneRun(done, "h1")
	l, _ := r.admitsAt(done, "h1")
	id, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, l.RunID, id)
	assert.NotEqual(t, lost.RunID, id)
}

// The same for a look at h2, whose judgement after the end of the h1 run failed.
func TestQuotaRefusal_ANewHeadWithARunLeft(t *testing.T) {
	r := newRig(t)
	done := r.lane(model.Done)
	done.Look = "h2"
	r.losesToADoneRun(done, "h2")
	l, _ := r.admitsAt(done, "h2")
	_, err := r.svc.Admit(r.ctx, r.ask("h2"))
	require.NoError(t, err)
	assert.Equal(t, "h2", l.Head)
}

// Both runs of the day are used and midnight comes after the reservation lost: the new day
// has a run.
func TestQuotaRefusal_MidnightBefore(t *testing.T) {
	r := newRig(t)
	done := r.lane(model.Done)
	done.Count = model.RunsPerDay
	var next *model.Lane
	_, refused := r.losesToADoneRun(done, "h1", func() {
		r.now = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
		next, _ = r.admitsAt(done, "h1") // the second try, on the new day
	})
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.NoError(t, err)
	assert.Equal(t, "2026-12-31", refused.Day)
	assert.Equal(t, "2026-12-31", next.Day)
}

// Every reservation is lost to a run that is over at once, and the day never runs out: the
// look gives up as busy, and nothing is sent back.
func TestQuotaRefusal_GivesUpAsBusy(t *testing.T) {
	r := newRig(t)
	done := r.lane(model.Done)
	for range 3 {
		r.losesToADoneRun(done, "h1")
	}
	_, err := r.svc.Admit(r.ctx, r.ask("h1"))
	require.ErrorIs(t, err, repair.ErrBusy)
}
