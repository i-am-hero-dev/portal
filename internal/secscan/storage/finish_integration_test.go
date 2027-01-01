//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan/model"
)

// "Refused" and "stored by an earlier try" are two answers: only the second one has a
// result to report.
func TestMongo_FinishTellsARefusalFromARepeat(t *testing.T) {
	ctx, s, id := open(t)
	at := time.Date(2026, 1, 2, 3, 4, 5, 678_912_345, time.UTC) // MongoDB keeps 678 ms of it
	finish := func(at time.Time, commits int) (*model.Result, bool) {
		r, stored, err := s.Finish(ctx, id, &model.Result{StartedAt: at, EndedAt: at.Add(time.Minute), Commits: commits})
		require.NoError(t, err)
		return r, stored
	}
	r, stored := finish(at, 1)
	assert.Nil(t, r, "never turned on")
	assert.False(t, stored)

	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	r, stored = finish(at, 1)
	assert.True(t, stored)
	assert.Equal(t, 1, r.Commits)
	r, stored = finish(at, 2)
	assert.False(t, stored)
	require.NotNil(t, r)
	assert.Equal(t, 1, r.Commits, "what is stored, not what the repeat says")

	for _, near := range []time.Duration{-time.Millisecond, -time.Hour} {
		r, stored = finish(at.Add(near), 3)
		assert.Nil(t, r, "an older scan")
		assert.False(t, stored)
	}
	require.NoError(t, s.SetInterval(ctx, id, 1, 0, false))
	r, _ = finish(at, 4)
	assert.NotNil(t, r, "accepted before it was turned off")
	r, _ = finish(at.Add(time.Millisecond), 4)
	assert.Nil(t, r, "off")
	require.NoError(t, s.SetInterval(ctx, id, 2, 7, false))
	r, _ = finish(at.Add(time.Millisecond), 4)
	assert.Nil(t, r, "on again: it began before")
}

// A repeat gives back the first result, with what happened to the record since: a problem
// that a person passed, the scan turned off and on again. A pass of the rules is none for
// the model.
func TestMongo_ARepeatedResultKeepsWhatHappenedSince(t *testing.T) {
	ctx, s, id := open(t)
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, true))
	require.NoError(t, s.Move(ctx, id, 0, repo, "", "a"))
	require.NoError(t, s.MoveRead(ctx, id, 0, 0, repo, "", "a"))
	first := &model.Result{StartedAt: readAt, EndedAt: readAt, Commits: 1, Problems: []model.Problem{{Repo: repo, Why: "too large", From: "a", Head: "c"}}}
	_, stored, err := s.Finish(ctx, id, first)
	require.NoError(t, err)
	require.True(t, stored)
	require.NoError(t, s.Pass(ctx, id, repo, "a", "c"))
	scan, err := s.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "a", scan.ReadCheckpoint(repo))
	require.NoError(t, s.SetInterval(ctx, id, 1, 0, true))
	require.NoError(t, s.SetInterval(ctx, id, 2, 7, true))

	got, stored, err := s.Finish(ctx, id, &model.Result{StartedAt: readAt, EndedAt: readAt.Add(time.Hour), Commits: 9})
	require.NoError(t, err)
	assert.False(t, stored)
	require.NotNil(t, got)
	assert.Equal(t, 1, got.Commits)
	require.Len(t, got.Problems, 1)
	assert.True(t, got.Problems[0].Passed)
}
