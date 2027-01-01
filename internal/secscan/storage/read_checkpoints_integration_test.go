//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
)

func TestMongo_ALateCheckpointOfAModelIsRefused(t *testing.T) {
	ctx, s, id := open(t)
	require.ErrorIs(t, s.MoveRead(ctx, id, 0, 0, repo, "", "a"), secscan.ErrMoved, "no record")
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	require.ErrorIs(t, s.MoveRead(ctx, id, 0, 1, repo, "", "a"), secscan.ErrMoved, "no model reads")
	require.NoError(t, s.SetInterval(ctx, id, 1, 7, true))
	require.NoError(t, s.MoveRead(ctx, id, 0, 1, repo, "", "a"))
	require.NoError(t, s.MoveRead(ctx, id, 0, 1, repo, "", "a"), "the answer was lost")
	require.NoError(t, s.MoveRead(ctx, id, 0, 1, repo, "a", "c"))
	require.NoError(t, s.MoveRead(ctx, id, 0, 1, repo, "a", "c"), "the answer was lost")
	require.ErrorIs(t, s.MoveRead(ctx, id, 0, 1, repo, "a", "b"), secscan.ErrMoved, "an older scan ends")
	require.NoError(t, s.Move(ctx, id, 0, repo, "", "r"))
	scan, err := s.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, []model.Checkpoint{{Repo: repo, SHA: "c"}}, scan.ReadRepos)
	assert.Equal(t, []model.Checkpoint{{Repo: repo, SHA: "r"}}, scan.Repos, "each part has its own")

	require.NoError(t, s.SetInterval(ctx, id, 2, 7, false))
	require.NoError(t, s.SetInterval(ctx, id, 3, 7, true))
	require.ErrorIs(t, s.MoveRead(ctx, id, 0, 1, repo, "", "d"), secscan.ErrMoved, "of a scan from before the model was off")
	require.NoError(t, s.MoveRead(ctx, id, 0, 2, repo, "", "d"))
	require.NoError(t, s.SetInterval(ctx, id, 4, 0, true))
	require.ErrorIs(t, s.MoveRead(ctx, id, 1, 2, repo, "", "e"), secscan.ErrMoved, "the scan is off")
	require.NoError(t, s.SetInterval(ctx, id, 5, 7, true))
	require.ErrorIs(t, s.MoveRead(ctx, id, 0, 2, repo, "", "e"), secscan.ErrMoved, "of a scan from before it was off")
	require.NoError(t, s.MoveRead(ctx, id, 1, 2, repo, "", "e"))
}

// What was pushed while no model read is never paid for, so its checkpoints and its result go.
func TestMongo_TurnedOffForgetsWhereAModelStood(t *testing.T) {
	for name, off := range map[string]struct {
		days   int
		models bool
	}{"the model": {7, false}, "the scan": {0, true}} {
		t.Run(name, func(t *testing.T) {
			ctx, s, id := open(t)
			at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
			require.NoError(t, s.SetInterval(ctx, id, 0, 7, true))
			require.NoError(t, s.Move(ctx, id, 0, repo, "", "r"))
			require.NoError(t, s.MoveRead(ctx, id, 0, 0, repo, "", "a"))
			_, _, err := s.Finish(ctx, id, &model.Result{StartedAt: at, EndedAt: at, Commits: 4, Read: &model.ReadResult{Commits: 3}})
			require.NoError(t, err)

			require.NoError(t, s.SetInterval(ctx, id, 1, 1, true))
			scan, err := s.Get(ctx, id)
			require.NoError(t, err)
			assert.Equal(t, "a", scan.ReadCheckpoint(repo), "another interval changes nothing")
			require.NotNil(t, scan.Last.Read)
			assert.Equal(t, 3, scan.Last.Read.Commits)

			require.NoError(t, s.SetInterval(ctx, id, 2, off.days, off.models))
			scan, err = s.Get(ctx, id)
			require.NoError(t, err)
			assert.Empty(t, scan.ReadRepos)
			assert.Nil(t, scan.Last.Read)
			assert.Equal(t, 4, scan.Last.Commits, "the result of the rules stays")
			assert.Equal(t, "r", scan.Checkpoint(repo))
		})
	}
}

func TestMongo_PassOnlyAProblemOfTheModel(t *testing.T) {
	ctx, s, id := open(t)
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	require.ErrorIs(t, s.PassRead(ctx, id, repo, "a", "c"), secscan.ErrMoved, "no record")
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, true))
	require.NoError(t, s.Move(ctx, id, 0, repo, "", "a"))
	require.NoError(t, s.MoveRead(ctx, id, 0, 0, repo, "", "a"))
	_, _, err := s.Finish(ctx, id, &model.Result{StartedAt: at, EndedAt: at, Read: &model.ReadResult{Problems: []model.Problem{
		{Repo: "acme/site", Why: "failed"}, {Repo: repo, Why: "nobody", From: "a", Head: "c"},
	}}})
	require.NoError(t, err)

	require.ErrorIs(t, s.Pass(ctx, id, repo, "a", "c"), secscan.ErrMoved, "it is no problem of the rules")
	require.ErrorIs(t, s.PassRead(ctx, id, repo, "a", "d"), secscan.ErrMoved, "a commit that no scan named")
	require.NoError(t, s.PassRead(ctx, id, repo, "a", "c"))
	require.ErrorIs(t, s.PassRead(ctx, id, repo, "a", "c"), secscan.ErrMoved, "twice")
	scan, err := s.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "c", scan.ReadCheckpoint(repo))
	assert.Equal(t, "a", scan.Checkpoint(repo))
	assert.False(t, scan.Last.Read.Problems[0].Passed)
	assert.True(t, scan.Last.Read.Problems[1].Passed)
}
