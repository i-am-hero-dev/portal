//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair/model"
	"iamhero.dev/internal/repair/storage"
	"iamhero.dev/pkg/utc"
)

// dirty is a free lane on which the run before left all that a run can leave: a lease that
// still holds, a head to judge, the mark of a dropped reservation. count are its runs of the day
// of at.
func dirty(t *testing.T, count int, at time.Time) *storage.Storage {
	t.Helper()
	s := lanes(t)
	for range count {
		finished(t, s, look("h0", at), "")
	}
	old := look("h0", at)
	old.Why, old.TaskKey = "paused", "DEMO-9"
	if count < model.RunsPerDay {
		reserved(t, s, old)
		old.Left = true
		ok, err := s.Drop(t.Context(), old)
		yes(t, ok, err)
	} else {
		ok, err := s.RefuseUsedUp(t.Context(), old)
		yes(t, ok, err)
	}
	ok, err := s.TakeHandoff(t.Context(), old, at, at.Add(time.Hour))
	yes(t, ok, err)
	ok, err = s.Finish(t.Context(), old, "h1")
	yes(t, ok, err)
	l := stored(t, s)
	require.NotNil(t, l.HandoffUntil)
	require.Equal(t, "h1", l.Look)
	return s
}

// wins says that the whole lane is the one of l now, with nothing of the run before. Only
// the number of the tries of a hand-over goes on.
func wins(t *testing.T, s *storage.Storage, l *model.Lane, phase string, count int) {
	t.Helper()
	got := stored(t, s)
	want := *l
	want.Phase, want.Count, want.HandoffTry = phase, count, got.HandoffTry
	assert.Equal(t, &want, got)
	assert.Positive(t, got.HandoffTry)
}

func TestReserve_StartsClean(t *testing.T) {
	for name, c := range map[string]struct {
		at    time.Time
		count int
	}{
		"the same day": {noon.Add(time.Second), 2},
		"a new day":    {noon.AddDate(0, 0, 1), 1},
	} {
		t.Run(name, func(t *testing.T) {
			s := dirty(t, 1, noon)
			wins(t, s, reserved(t, s, look("h2", c.at)), model.Reserved, c.count)
		})
	}
}

// The lease of the run before would keep the refusal from its own hand-over.
func TestRefuse_StartsClean(t *testing.T) {
	s, l := dirty(t, 1, noon), look("h2", noon.Add(time.Second))
	l.Why = "the day budget is used up"
	ok, err := s.Refuse(t.Context(), l)
	yes(t, ok, err)
	wins(t, s, l, model.Ending, 1)
	ok, err = s.TakeHandoff(t.Context(), l, noon.Add(time.Second), noon.Add(time.Minute))
	yes(t, ok, err)
}

func TestRefuseUsedUp_StartsClean(t *testing.T) {
	now := utc.Now().Truncate(time.Millisecond) // the database judges the day by its own clock
	s, l := dirty(t, model.RunsPerDay, now), look("h2", now.Add(time.Second))
	l.Why = "both runs of the day are used"
	ok, err := s.RefuseUsedUp(t.Context(), l)
	yes(t, ok, err)
	wins(t, s, l, model.Ending, model.RunsPerDay)
}
