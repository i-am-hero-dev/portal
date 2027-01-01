package service_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
)

// ends reports the end of the run of l and expects its head sent back.
func (r *rig) ends(l *model.Lane, head string) {
	r.t.Helper()
	r.ended(l)
	r.sendsBack(l, 1, head)
	require.NoError(r.t, r.svc.Ended(r.ctx, alice, l.RunID))
}

// A push made a new head while the old one has its run: it waits; after the end, the
// hand-over sees the new head and has it judged anew instead of sending anything back.
func TestAdmit_OtherHeadWaits(t *testing.T) {
	r := newRig(t)
	first, _ := r.admits()
	r.get(first)
	_, err := r.svc.Admit(r.ctx, r.ask("h2"))
	require.ErrorIs(t, err, repair.ErrBusy)
	r.ended(first)
	r.judges(first, 1, "h2", nil)
	require.NoError(t, r.svc.Ended(r.ctx, alice, first.RunID))
	second, _ := r.admitsAt(r.lane(model.Done), "h2")
	id, err := r.svc.Admit(r.ctx, r.ask("h2"))
	require.NoError(t, err)
	assert.Equal(t, second.RunID, id)
	assert.NotEqual(t, first.RunID, id)
}

// Two runs per repo and pull request in a UTC day, over its heads; a real run is never
// given back.
func TestAdmit_Quota(t *testing.T) {
	r := newRig(t)
	done := r.lane(model.Done)
	for _, head := range []string{"h1", "h2"} {
		l, _ := r.admitsAt(done, head)
		_, err := r.svc.Admit(r.ctx, r.ask(head))
		require.NoError(t, err)
		assert.Equal(t, "2026-12-30", l.Day)
		r.ends(l, head)
	}
	lost, refused := &model.Lane{}, &model.Lane{}
	r.free(done, "h3")
	r.mayRun(nil)
	r.reserve(lost, false) // the day is used up
	r.get(done)
	r.owned(false)
	r.refuseUsedUp(refused, true)
	r.sendsBack(refused, 1, "h3")
	_, err := r.svc.Admit(r.ctx, r.ask("h3"))
	require.ErrorIs(t, err, repair.ErrQuota)
	assert.Equal(t, repair.ErrQuota.Error(), refused.Why)
	assert.Equal(t, "2026-12-30", refused.Day)

	other := r.ask("h3") // the same number in another repo is another pull request
	other.Repo = "acme/blog"
	blog, run := &model.Lane{}, r.stored(r.lane(model.Done), "")
	r.lanes.EXPECT().Get(anyCtx, alice, "acme/blog", 7).Return(nil, repair.ErrNotFound).Once()
	r.owned(false)
	r.read(r.review())
	r.current(at("h3"))
	r.mayRun(nil)
	r.reserve(blog, true)
	r.makes(blog, "h3")
	r.inserts(blog, run, "h3")
	_, err = r.svc.Admit(r.ctx, other)
	require.NoError(t, err)
	assert.Equal(t, "acme/blog", run.Repair.Repo)
	r.ends(blog, "h3")

	r.now = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC) // UTC midnight
	next, _ := r.admitsAt(done, "h3")
	_, err = r.svc.Admit(r.ctx, r.ask("h3"))
	require.NoError(t, err)
	assert.Equal(t, "2026-12-31", next.Day)
}

// A run that was made and ran is never given back: two real runs use the day up.
func TestQuota_ARealRunIsNeverGivenBack(t *testing.T) {
	r := newRig(t)
	first, _ := r.admits()
	r.ends(first, "h1")
	second, _ := r.admitsAt(r.lane(model.Done), "h2")
	_, err := r.svc.Admit(r.ctx, r.ask("h2"))
	require.NoError(t, err)
	r.ends(second, "h2")
	r.sweep() // no Drop and no DropRun is expected anywhere: both stay counted
}
