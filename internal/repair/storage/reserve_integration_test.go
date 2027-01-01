//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/repair/model"
)

// Nobody had the pull request yet: both looks try to insert its lane.
func TestReserve_TwoLooksAtANewPullRequest(t *testing.T) {
	s := lanes(t)
	winner := atOnce(t, look("h1", noon), look("h2", noon), s.Reserve)
	l := stored(t, s)
	assert.Equal(t, winner.RunID, l.RunID)
	assert.Equal(t, winner.Head, l.Head)
	assert.Equal(t, model.Reserved, l.Phase)
	assert.Equal(t, 1, l.Count)
}

func TestReserve_TheLastRunOfTheDayGoesToOneOfTwoLooks(t *testing.T) {
	s := lanes(t)
	for range model.RunsPerDay - 1 {
		finished(t, s, look("h0", noon), "")
	}
	winner := atOnce(t, look("h1", noon), look("h2", noon), s.Reserve)
	l := stored(t, s)
	assert.Equal(t, winner.RunID, l.RunID)
	assert.Equal(t, winner.TaskID, l.TaskID)
	assert.Equal(t, model.Reserved, l.Phase)
	assert.Equal(t, model.RunsPerDay, l.Count)
}

// Both looks read the lane as free. The second one writes after the first.
func TestReserve_AStaleLookChangesNothing(t *testing.T) {
	s := lanes(t)
	finished(t, s, look("h0", noon), "")
	first, second := look("h1", noon), look("h2", noon.Add(time.Second))
	reserved(t, s, first)
	before := stored(t, s)
	ok, err := s.Reserve(t.Context(), second)
	no(t, ok, err)
	assert.Equal(t, before, stored(t, s), "owner, phase and count are the first one's")
	assert.Equal(t, first.RunID, before.RunID)
	assert.Equal(t, 2, before.Count)
}

func TestReserve_NotWhileARunOwnsTheLane(t *testing.T) {
	for _, phase := range model.Unfinished {
		t.Run(phase, func(t *testing.T) {
			s := lanes(t)
			owner := reserved(t, s, look("h1", noon))
			moved(t, s, owner, model.Reserved, phase)
			for _, at := range []time.Time{noon, noon.AddDate(0, 0, 1)} {
				ok, err := s.Reserve(t.Context(), look("h2", at))
				no(t, ok, err)
			}
			l := stored(t, s)
			assert.Equal(t, owner.RunID, l.RunID)
			assert.Equal(t, phase, l.Phase)
			assert.Equal(t, model.DayOf(noon), l.Day)
			assert.Equal(t, 1, l.Count)
		})
	}
}

// The day is used up; UTC midnight gives new runs, and a look that read its clock before
// midnight does not take the lane back to the old day.
func TestReserve_ANewUTCDay(t *testing.T) {
	s := lanes(t)
	for range model.RunsPerDay {
		finished(t, s, look("h1", noon), "")
	}
	midnight := time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
	late := look("h2", midnight.Add(-time.Millisecond))
	ok, err := s.Reserve(t.Context(), late)
	no(t, ok, err)
	finished(t, s, look("h2", midnight), "")
	l := stored(t, s)
	assert.Equal(t, "2026-12-31", l.Day)
	assert.Equal(t, 1, l.Count)
	ok, err = s.Reserve(t.Context(), late)
	no(t, ok, err)
	assert.Equal(t, l, stored(t, s))
}

func TestReserve_TwoLooksAtTheFirstRunOfANewDay(t *testing.T) {
	s := lanes(t)
	for range model.RunsPerDay {
		finished(t, s, look("h1", noon), "")
	}
	tomorrow := noon.AddDate(0, 0, 1)
	winner := atOnce(t, look("h2", tomorrow), look("h3", tomorrow), s.Reserve)
	l := stored(t, s)
	assert.Equal(t, winner.RunID, l.RunID)
	assert.Equal(t, model.Reserved, l.Phase)
	assert.Equal(t, 1, l.Count)
}
