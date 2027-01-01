//go:build integration

package storage_test

import (
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
)

// ofBtoA is what the release of B at 120 s decided, from what it read then.
func ofBtoA(t *testing.T, r *releaseRig) (*model.Session, *model.IntervalSwitch) {
	t.Helper()
	row, err := r.store.FindSession(r.ctx, "s1")
	require.NoError(t, err)
	ivs, err := r.store.IntervalsForSession(r.ctx, "s1")
	require.NoError(t, err)
	require.Len(t, ivs, 2)
	r.tasks["B"].Claim = nil
	at := r.at(120)
	return row, &model.IntervalSwitch{End: &ivs[1], At: at, Next: ivs[0].Binding(), From: model.StartAfter(at)}
}

func holdsAandB(t *testing.T) *releaseRig {
	t.Helper()
	r := newReleaseRig(t)
	r.claim(0, "A")
	r.claim(60, "B")
	return r
}

func TestSwitchInterval_OneOfTwoWins(t *testing.T) {
	r := holdsAandB(t)
	r.tasks["B"].Claim = nil
	at := r.at(120)
	b := model.Binding{TaskID: r.tasks["B"].ID, TaskKey: "B"}
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() { errs[i] = r.svc.EndTask(r.ctx, "s1", b, at) })
	}
	wg.Wait()
	for _, err := range errs {
		require.NoError(t, err)
	}
	r.works("A")
}

// The session ends after the release moved the row and before it opened A.
func TestSwitchInterval_ClosedMeanwhile(t *testing.T) {
	r := holdsAandB(t)
	row, sw := ofBtoA(t, r)
	moved, err := r.store.MoveBinding(r.ctx, row, sw.Next, r.now)
	require.NoError(t, err)
	require.True(t, moved)
	end := r.at(121)
	require.NoError(t, r.store.ApplySession(r.ctx, &model.SessionUpdate{SessionID: "s1", At: end, EndedAt: &end, Closed: true, Unbind: true}))
	require.NoError(t, r.store.SwitchInterval(r.ctx, "s1", sw))
	r.works("")
	assert.Empty(t, r.covers(122), "it ends with the session")

	moved, err = r.store.MoveBinding(r.ctx, row, sw.Next, r.now)
	require.NoError(t, err)
	assert.False(t, moved, "nor is the row bound again")
}

// The row is on C already, whose interval is not stored yet.
func TestSwitchInterval_TheRowWentOn(t *testing.T) {
	r := holdsAandB(t)
	_, sw := ofBtoA(t, r)
	c := model.Binding{ID: bson.NewObjectID(), TaskID: r.tasks["C"].ID, TaskKey: "C"}
	require.NoError(t, r.store.ApplySession(r.ctx, &model.SessionUpdate{SessionID: "s1", At: r.at(121), Bind: &c}))
	require.NoError(t, r.store.SwitchInterval(r.ctx, "s1", sw))
	_, open := r.open()
	assert.Empty(t, open)
}

func TestMoveBinding_NotOfAClosedSession(t *testing.T) {
	r := holdsAandB(t)
	row, sw := ofBtoA(t, r)
	end := r.at(121)
	require.NoError(t, r.store.ApplySession(r.ctx, &model.SessionUpdate{SessionID: "s1", At: end, EndedAt: &end, Closed: true}))
	moved, err := r.store.MoveBinding(r.ctx, row, sw.Next, r.now)
	require.NoError(t, err)
	assert.False(t, moved)
}

// C is claimed over MCP, which writes no row, before the release opened A.
func TestSwitchInterval_ANewerClaimWins(t *testing.T) {
	r := holdsAandB(t)
	row, sw := ofBtoA(t, r)
	_, err := r.store.MoveBinding(r.ctx, row, sw.Next, r.now)
	require.NoError(t, err)
	c := model.Binding{ID: bson.NewObjectID(), TaskID: r.tasks["C"].ID, TaskKey: "C"}
	sw.End = nil // B ended by the claim or by the release: what follows is the same
	require.NoError(t, r.store.BindInterval(r.ctx, "s1", c, r.at(121)))
	require.NoError(t, r.store.SwitchInterval(r.ctx, "s1", sw))
	_, open := r.open()
	assert.Equal(t, []string{"C"}, open)
	assert.NotContains(t, r.covers(122), "A", "it ends where the claim begins")
}

// A was opened again at t, and C is claimed two seconds later.
func TestBindInterval_EndsWhatWasReopened(t *testing.T) {
	r := holdsAandB(t)
	row, sw := ofBtoA(t, r)
	_, err := r.store.MoveBinding(r.ctx, row, sw.Next, r.now)
	require.NoError(t, err)
	require.NoError(t, r.store.SwitchInterval(r.ctx, "s1", sw))
	r.claim(122, "C")
	r.works("C")
	assert.Contains(t, r.covers(121), "A", "it ended before its From and still covers")
}

// The writes of a claim and of a release mix in any order.
func TestBindInterval_AtTheMomentOfARelease(t *testing.T) {
	for range 15 {
		r := holdsAandB(t)
		row, sw := ofBtoA(t, r)
		_, err := r.store.MoveBinding(r.ctx, row, sw.Next, r.now)
		require.NoError(t, err)
		c := model.Binding{ID: bson.NewObjectID(), TaskID: r.tasks["C"].ID, TaskKey: "C"}
		var wg sync.WaitGroup
		var claimed, released error
		wg.Go(func() { claimed = r.store.BindInterval(r.ctx, "s1", c, r.now) })
		wg.Go(func() { released = r.store.SwitchInterval(r.ctx, "s1", sw) })
		wg.Wait()
		require.NoError(t, claimed)
		require.NoError(t, released)
		_, open := r.open()
		require.Equal(t, []string{"C"}, open)
	}
}

// What was read before the release is under a claim that is over.
func TestSwitchInterval_LeavesAReclaimedInterval(t *testing.T) {
	r := holdsAandB(t)
	row, sw := ofBtoA(t, r)
	r.claim(119, "B")
	moved, err := r.store.MoveBinding(r.ctx, row, sw.Next, r.now)
	require.NoError(t, err)
	assert.False(t, moved)
	require.NoError(t, r.store.SwitchInterval(r.ctx, "s1", sw))
	r.works("B")
}
