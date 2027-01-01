package runnercli

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// keptPool is a runner of maxRuns limit that keeps kept places for Codex.
func keptPool(limit, kept int) *keeperPool {
	return &keeperPool{awake: func(*zap.Logger) func() { return func() {} }, places: places{limit: limit, kept: kept}}
}

func slot(p *keeperPool, codex bool) *runSlot { return &runSlot{p: p, codex: codex} }

// request is one request for work: what it may bring, and whether it goes out at all.
func request(p *keeperPool) (codexOnly, ok bool) {
	codexOnly, ok = p.startLease()
	p.endLease()
	return codexOnly, ok
}

func assertRequest(t *testing.T, p *keeperPool, codexOnly, ok bool) {
	t.Helper()
	gotOnly, gotOK := request(p)
	assert.Equal(t, codexOnly, gotOnly, "codex only")
	assert.Equal(t, ok, gotOK, "goes out")
}

func TestPlaces_OthersLeaveTheKeptOnes(t *testing.T) {
	t.Parallel()
	p := keptPool(5, 3)
	slot(p, false).take()
	assertRequest(t, p, false, true)
	slot(p, false).take()
	assertRequest(t, p, true, true)
}

func TestPlaces_ThreeReviewsAtOnce(t *testing.T) {
	t.Parallel()
	p := keptPool(5, 3)
	slot(p, false).take()
	slot(p, false).take()
	for range 3 {
		require.True(t, slot(p, true).tryTake())
	}
	assertRequest(t, p, false, false)

	p = keptPool(5, 3)
	for range 3 {
		slot(p, true).take()
	}
	assertRequest(t, p, false, true)
	slot(p, false).take()
	assertRequest(t, p, false, true)
	slot(p, false).take()
	assertRequest(t, p, false, false)
}

func TestPlaces_AWaiterDoesNotTakeAKeptPlace(t *testing.T) {
	t.Parallel()
	p := keptPool(5, 3)
	first, second, waits := slot(p, false), slot(p, false), slot(p, false)
	first.take()
	second.take()
	require.False(t, waits.tryTake())
	assertRequest(t, p, true, true)

	first.leave()
	assertRequest(t, p, true, true) // the general place is the waiter's
	require.True(t, waits.tryTake())
}

func TestPlaces_AnOpenRequestHoldsItsPlace(t *testing.T) {
	t.Parallel()
	p := keptPool(2, 1)
	slot(p, false).take()
	only, ok := p.startLease()
	require.True(t, only && ok)
	review := slot(p, true)
	require.False(t, review.tryTake(), "the request may bring a run")
	p.endLease()
	require.True(t, review.tryTake())
}

func TestPlaces_NoSetting(t *testing.T) {
	t.Parallel()
	p := keptPool(3, 0)
	slot(p, true).take()
	for range 2 {
		assertRequest(t, p, false, true)
		require.True(t, slot(p, false).tryTake())
	}
	assertRequest(t, p, false, false)
}

// A session that is followed, also one adopted after a restart, is of the kind of its agent.
func TestPlaces_TheKindFollowsTheSession(t *testing.T) {
	t.Parallel()
	p := keptPool(5, 3)
	p.newSlot(&hostedCodex{}).take()
	p.newSlot(nil).take()
	assert.EqualValues(t, 2, p.active.Load())
	assert.EqualValues(t, 1, p.codex.Load())
}

// The loop counts its own Codex sessions: those that start, before they are followed.
func TestPlaces_AStartingCodexSessionIsNotGeneral(t *testing.T) {
	t.Parallel()
	p := keptPool(3, 2)
	p.places.others = func() (int, int) { return 1, 1 }
	assertRequest(t, p, false, true)
}
