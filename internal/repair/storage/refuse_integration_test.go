//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/pkg/utc"
)

// The hand-over of a head that gets no run wins the lane and uses no run of the day.
func TestRefuse_WinsAFreeLane(t *testing.T) {
	s := lanes(t)
	first := look("h1", noon)
	first.Why = "the day budget is used up"
	ok, err := s.Refuse(t.Context(), first)
	yes(t, ok, err)
	l := stored(t, s)
	assert.Equal(t, first.RunID, l.RunID)
	assert.Equal(t, model.Ending, l.Phase)
	assert.Equal(t, first.Why, l.Why)
	assert.Zero(t, l.Count)

	ok, err = s.Reserve(t.Context(), look("h1", noon))
	no(t, ok, err)
	assert.Equal(t, l, stored(t, s), "no look is admitted during the hand-over")
}

func TestRefuse_KeepsTheCountOfTheDay(t *testing.T) {
	s := lanes(t)
	finished(t, s, look("h1", noon), "")
	ok, err := s.Refuse(t.Context(), look("h2", noon))
	yes(t, ok, err)
	assert.Equal(t, 1, stored(t, s).Count)
}

// The refusal and the reservation of another look meet: one of them has the lane.
func TestRefuse_AgainstAReservation(t *testing.T) {
	s := lanes(t)
	refused, admitted := look("h1", noon), look("h1", noon)
	winner := atOnce(t, refused, admitted, func(ctx context.Context, l *model.Lane) (bool, error) {
		if l == refused {
			return s.Refuse(ctx, l)
		}
		return s.Reserve(ctx, l)
	})
	l := stored(t, s)
	assert.Equal(t, winner.RunID, l.RunID)
	if winner == refused {
		assert.Equal(t, model.Ending, l.Phase)
		assert.Zero(t, l.Count)
		return
	}
	assert.Equal(t, model.Reserved, l.Phase)
	assert.Equal(t, 1, l.Count)
}

func TestRefuse_NotOverARun(t *testing.T) {
	s := lanes(t)
	reserved(t, s, look("h1", noon))
	before := stored(t, s)
	ok, err := s.Refuse(t.Context(), look("h1", noon))
	no(t, ok, err)
	assert.Equal(t, before, stored(t, s))
}

// The quota refuses only while the day of the look is used up.
func TestRefuseUsedUp(t *testing.T) {
	s, now := lanes(t), utc.Now() // the database judges the day by its own clock
	ok, err := s.RefuseUsedUp(t.Context(), look("h1", now))
	no(t, ok, err)
	_, err = s.Get(t.Context(), alice, shop, 7)
	require.ErrorIs(t, err, repair.ErrNotFound, "no lane is made")

	finished(t, s, look("h1", now), "")
	ok, err = s.RefuseUsedUp(t.Context(), look("h1", now))
	no(t, ok, err) // a run is left

	second := reserved(t, s, look("h1", now))
	ok, err = s.RefuseUsedUp(t.Context(), look("h1", now))
	no(t, ok, err) // used up, and a run owns the lane
	assert.Equal(t, second.RunID, stored(t, s).RunID)

	moved(t, s, second, model.Reserved, model.Done)
	ok, err = s.RefuseUsedUp(t.Context(), look("h1", now.AddDate(0, 0, 1)))
	no(t, ok, err) // a new day has runs

	last := look("h1", now)
	ok, err = s.RefuseUsedUp(t.Context(), last)
	yes(t, ok, err)
	l := stored(t, s)
	assert.Equal(t, last.RunID, l.RunID)
	assert.Equal(t, model.Ending, l.Phase)
	assert.Equal(t, model.RunsPerDay, l.Count)
}

// The lane was made before midnight and the write comes after it: the new day has its runs.
func TestRefuseUsedUp_AfterMidnight(t *testing.T) {
	s, before := lanes(t), utc.Now().AddDate(0, 0, -1)
	finished(t, s, look("h1", before), "")
	finished(t, s, look("h1", before), "")
	ok, err := s.RefuseUsedUp(t.Context(), look("h1", before))
	no(t, ok, err)
}
