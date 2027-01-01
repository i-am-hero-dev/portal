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

// The start of the run and its end were decided on the same snapshot of a made lane.
func TestMove_TwoSnapshotsOfOneLane(t *testing.T) {
	s := lanes(t)
	run := reserved(t, s, look("h1", noon))
	moved(t, s, run, model.Reserved, model.Made)
	start, end := stored(t, s), stored(t, s)
	to := map[*model.Lane]string{start: model.Started, end: model.Ending}
	winner := atOnce(t, start, end, func(ctx context.Context, l *model.Lane) (bool, error) {
		return s.Move(ctx, l, []string{model.Made}, to[l])
	})
	l := stored(t, s)
	assert.Equal(t, to[winner], l.Phase)
	assert.Equal(t, run.RunID, l.RunID)
	assert.Equal(t, 1, l.Count)
}

func TestMove_AStaleSnapshotChangesNothing(t *testing.T) {
	s := lanes(t)
	reserved(t, s, look("h1", noon))
	early, late := stored(t, s), stored(t, s)
	moved(t, s, early, model.Reserved, model.Made)
	before := stored(t, s)
	ok, err := s.Move(t.Context(), late, []string{model.Reserved}, model.Ending)
	no(t, ok, err)
	ok, err = s.Drop(t.Context(), late)
	no(t, ok, err)
	assert.Equal(t, before, stored(t, s))
}

// The lane has a later run in the very phase that the earlier one's writer expects.
func TestMove_AnEarlierRunDoesNotMoveALaterOne(t *testing.T) {
	s := lanes(t)
	earlier := finished(t, s, look("h1", noon), "")
	later := reserved(t, s, look("h1", noon))
	before := stored(t, s)
	ok, err := s.Move(t.Context(), earlier, []string{model.Reserved}, model.Made)
	no(t, ok, err)
	ok, err = s.Drop(t.Context(), earlier)
	no(t, ok, err)
	assert.Equal(t, before, stored(t, s))
	assert.Equal(t, later.RunID, before.RunID)
}

// Two sweeps drop one reservation: its run of the day goes back once.
func TestDrop_GivesTheRunBackOnce(t *testing.T) {
	s := lanes(t)
	finished(t, s, look("h0", noon), "")
	reserved(t, s, look("h1", noon))
	a, b := stored(t, s), stored(t, s)
	a.Left, b.Left = true, true
	winner := atOnce(t, a, b, s.Drop)
	l := stored(t, s)
	assert.Equal(t, winner.RunID, l.RunID)
	assert.Equal(t, 1, l.Count)
	assert.Equal(t, model.Ending, l.Phase)
	assert.True(t, l.Left)
}

// A made run stays counted: only a reservation can be dropped.
func TestDrop_OnlyAReservation(t *testing.T) {
	for _, phase := range []string{model.Made, model.Started, model.Ending, model.Done} {
		t.Run(phase, func(t *testing.T) {
			s := lanes(t)
			run := reserved(t, s, look("h1", noon))
			moved(t, s, run, model.Reserved, phase)
			ok, err := s.Drop(t.Context(), run)
			no(t, ok, err)
			l := stored(t, s)
			require.Equal(t, 1, l.Count)
			assert.Equal(t, phase, l.Phase)
		})
	}
}

// Left is kept by a move from a copy that does not know it, and the hand-over is told of it.
func TestMove_KeepsLeft(t *testing.T) {
	s := lanes(t)
	run := reserved(t, s, look("h1", noon))
	moved(t, s, run, model.Reserved, model.Made)
	old, marked := stored(t, s), stored(t, s)
	marked.Left = true
	moved(t, s, marked, model.Made, model.Made)
	moved(t, s, old, model.Made, model.Ending)
	require.False(t, old.Left)
	ok, err := s.TakeHandoff(t.Context(), old, noon, noon.Add(time.Minute))
	yes(t, ok, err)
	assert.True(t, old.Left)
	assert.True(t, stored(t, s).Left)
}

// A try read the made lane before another one marked it left: it starts nothing.
func TestMove_ALaneThatLeftIsNotStarted(t *testing.T) {
	s := lanes(t)
	run := reserved(t, s, look("h1", noon))
	moved(t, s, run, model.Reserved, model.Made)
	early, marking := stored(t, s), stored(t, s)
	marking.Left = true
	moved(t, s, marking, model.Made, model.Made)
	before := stored(t, s)
	ok, err := s.Move(t.Context(), early, []string{model.Made}, model.Started)
	no(t, ok, err)
	assert.Equal(t, before, stored(t, s))
}

// A mark that comes after the start changes nothing.
func TestMove_AStartedLaneIsNotMarkedLeft(t *testing.T) {
	s := lanes(t)
	run := reserved(t, s, look("h1", noon))
	moved(t, s, run, model.Reserved, model.Made)
	marking := stored(t, s)
	moved(t, s, stored(t, s), model.Made, model.Started)
	marking.Left = true
	before := stored(t, s)
	ok, err := s.Move(t.Context(), marking, []string{model.Made}, model.Made)
	no(t, ok, err)
	assert.Equal(t, before, stored(t, s))
}
