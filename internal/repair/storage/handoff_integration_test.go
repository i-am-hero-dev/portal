//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair/model"
)

const lease = time.Minute

// Two sweeps read the same ending lane: one of them hands it over.
func TestTakeHandoff_OneOfTwo(t *testing.T) {
	s := lanes(t)
	run := ending(t, s, look("h1", noon))
	winner := atOnce(t, stored(t, s), stored(t, s), func(ctx context.Context, l *model.Lane) (bool, error) {
		return s.TakeHandoff(ctx, l, noon, noon.Add(lease))
	})
	assert.EqualValues(t, 1, winner.HandoffTry)
	l := stored(t, s)
	assert.Equal(t, run.RunID, l.RunID)
	assert.Equal(t, model.Ending, l.Phase)
	assert.Equal(t, 1, l.Count)
	assert.EqualValues(t, 1, l.HandoffTry)
	require.NotNil(t, l.HandoffUntil)
	assert.True(t, noon.Add(lease).Equal(*l.HandoffUntil))
}

// The lease holds until its last millisecond; the try after it has the next number.
func TestTakeHandoff_AfterTheLease(t *testing.T) {
	s := lanes(t)
	first := ending(t, s, look("h1", noon))
	second := stored(t, s)
	ok, err := s.TakeHandoff(t.Context(), first, noon, noon.Add(lease))
	yes(t, ok, err)
	almost := noon.Add(lease - time.Millisecond)
	ok, err = s.TakeHandoff(t.Context(), second, almost, almost.Add(lease))
	no(t, ok, err)
	ok, err = s.TakeHandoff(t.Context(), second, noon.Add(lease), noon.Add(2*lease))
	yes(t, ok, err)
	assert.EqualValues(t, 2, second.HandoffTry)
}

func TestTakeHandoff_OnlyOfAnEndingLaneOfTheRun(t *testing.T) {
	s := lanes(t)
	run := reserved(t, s, look("h1", noon))
	for _, phase := range []string{model.Made, model.Started, model.Done} {
		ok, err := s.TakeHandoff(t.Context(), run, noon, noon.Add(lease))
		no(t, ok, err)
		moved(t, s, run, stored(t, s).Phase, phase)
	}
	ok, err := s.TakeHandoff(t.Context(), run, noon, noon.Add(lease))
	no(t, ok, err)
	ending(t, s, look("h1", noon))
	ok, err = s.TakeHandoff(t.Context(), run, noon, noon.Add(lease))
	no(t, ok, err) // the lane is a later run's
	assert.Zero(t, stored(t, s).HandoffTry)
}

// The first try stalls until its lease ran out and a second one took over. The stale one
// does not finish, neither before the second one nor after it.
func TestFinish_AStaleTryChangesNothing(t *testing.T) {
	s := lanes(t)
	stale := ending(t, s, look("h1", noon))
	next := stored(t, s)
	ok, err := s.TakeHandoff(t.Context(), stale, noon, noon.Add(lease))
	yes(t, ok, err)
	ok, err = s.TakeHandoff(t.Context(), next, noon.Add(lease), noon.Add(2*lease))
	yes(t, ok, err)

	before := stored(t, s)
	ok, err = s.Finish(t.Context(), stale, "")
	no(t, ok, err)
	assert.Equal(t, before, stored(t, s))

	ok, err = s.Finish(t.Context(), next, "h2")
	yes(t, ok, err)
	ok, err = s.Finish(t.Context(), stale, "")
	no(t, ok, err)
	l := stored(t, s)
	assert.Equal(t, model.Done, l.Phase)
	assert.Equal(t, "h2", l.Look)
	assert.Equal(t, next.RunID, l.RunID)
	assert.Equal(t, 1, l.Count, "a run that was handed over stays counted")
}

func TestFinish_TwoSnapshotsOfOneTry(t *testing.T) {
	s := lanes(t)
	run := ending(t, s, look("h1", noon))
	ok, err := s.TakeHandoff(t.Context(), run, noon, noon.Add(lease))
	yes(t, ok, err)
	a, b := stored(t, s), stored(t, s)
	next := map[*model.Lane]string{a: "h2", b: "h3"}
	winner := atOnce(t, a, b, func(ctx context.Context, l *model.Lane) (bool, error) { return s.Finish(ctx, l, next[l]) })
	l := stored(t, s)
	assert.Equal(t, next[winner], l.Look)
	assert.Equal(t, run.RunID, l.RunID)
	assert.Equal(t, model.Done, l.Phase)
	assert.Equal(t, 1, l.Count)
}

// The number of the try does not go back: until the later run takes its hand-over, the lane
// still has the number of the earlier one.
func TestFinish_AnEarlierRunDoesNotFinishALaterOne(t *testing.T) {
	s := lanes(t)
	earlier := finished(t, s, look("h1", noon), "")
	ending(t, s, look("h2", noon))
	before := stored(t, s)
	require.Equal(t, earlier.HandoffTry, before.HandoffTry)
	ok, err := s.Finish(t.Context(), earlier, "")
	no(t, ok, err)
	assert.Equal(t, before, stored(t, s))
}

// A head is judged for one run, and its clearing comes when a later run of the lane left
// the same head to judge again: it stays.
func TestLooked_OnlyOfItsRunAndHead(t *testing.T) {
	s := lanes(t)
	finished(t, s, look("h1", noon), "h2")
	early := stored(t, s)
	other := *early
	other.Look = "h3"
	require.NoError(t, s.Looked(t.Context(), &other))
	assert.Equal(t, "h2", stored(t, s).Look, "another head was judged")

	finished(t, s, look("h3", noon), "h2")
	require.NoError(t, s.Looked(t.Context(), early))
	assert.Equal(t, "h2", stored(t, s).Look, "a later run left it")
	require.NoError(t, s.Looked(t.Context(), stored(t, s)))
	assert.Empty(t, stored(t, s).Look)
}
