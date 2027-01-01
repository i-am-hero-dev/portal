//go:build integration

package storage

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

const repo = "acme/shop"

func open(t *testing.T) (context.Context, *Mongo, bson.ObjectID) {
	t.Helper()
	s := New(dockermongo.OwnDatabase(t))
	ctx := tenant.Set(context.Background(), "alice")
	require.NoError(t, s.EnsureIndexes(ctx))
	return ctx, s, bson.NewObjectID()
}

func TestMongo_TheIntervalOfAnOldPage(t *testing.T) {
	ctx, s, id := open(t)
	scan, err := s.Get(ctx, id)
	require.NoError(t, err)
	assert.False(t, scan.On(), "off when nobody set it")

	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range errs { // two people save the page of a project that has no record
		wg.Go(func() { errs[i] = s.SetInterval(ctx, id, 0, 7, false) })
	}
	wg.Wait()
	if errs[0] != nil {
		errs[0], errs[1] = errs[1], errs[0]
	}
	require.NoError(t, errs[0])
	require.ErrorIs(t, errs[1], secscan.ErrChanged)

	require.NoError(t, s.SetInterval(ctx, id, 1, 3, false))
	require.ErrorIs(t, s.SetInterval(ctx, id, 1, 9, false), secscan.ErrChanged)
	require.ErrorIs(t, s.SetInterval(ctx, id, 0, 9, false), secscan.ErrChanged)
	scan, err = s.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, 3, scan.EveryDays)

	other, err := s.Get(tenant.Set(ctx, "bob"), id)
	require.NoError(t, err)
	assert.False(t, other.On(), "another tenant")
}

func TestMongo_ALateCheckpointIsRefused(t *testing.T) {
	ctx, s, id := open(t)
	require.ErrorIs(t, s.Move(ctx, id, 0, repo, "", "a"), secscan.ErrMoved, "no record")
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	require.NoError(t, s.Move(ctx, id, 0, repo, "", "a"))
	require.NoError(t, s.Move(ctx, id, 0, "acme/site", "", "x"))
	require.NoError(t, s.Move(ctx, id, 0, repo, "", "a"), "the answer was lost")
	require.ErrorIs(t, s.Move(ctx, id, 0, repo, "", "b"), secscan.ErrMoved)
	require.NoError(t, s.Move(ctx, id, 0, repo, "a", "c"))
	require.NoError(t, s.Move(ctx, id, 0, repo, "a", "c"), "the answer was lost")
	require.ErrorIs(t, s.Move(ctx, id, 0, repo, "a", "b"), secscan.ErrMoved, "an older scan ends")
	scan, err := s.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, []model.Checkpoint{{Repo: repo, SHA: "c"}, {Repo: "acme/site", SHA: "x"}}, scan.Repos)

	require.NoError(t, s.SetInterval(ctx, id, 1, 0, false))
	require.ErrorIs(t, s.Move(ctx, id, 0, repo, "c", "d"), secscan.ErrMoved, "turned off")
	require.ErrorIs(t, s.Move(ctx, id, 1, repo, "c", "d"), secscan.ErrMoved, "still off")
	require.NoError(t, s.SetInterval(ctx, id, 2, 7, false))
	require.ErrorIs(t, s.Move(ctx, id, 0, repo, "c", "d"), secscan.ErrMoved, "of a scan from before that")
	require.ErrorIs(t, s.Move(ctx, id, 0, "acme/new", "", "n"), secscan.ErrMoved)
	require.NoError(t, s.Move(ctx, id, 1, repo, "c", "d"))
}

func TestMongo_ALateResultIsRefused(t *testing.T) {
	ctx, s, id := open(t)
	at := func(m int) time.Time { return time.Date(2026, 1, 2, 3, m, 0, 0, time.UTC) }
	finish := func(m int) bool {
		_, ok, err := s.Finish(ctx, id, &model.Result{StartedAt: at(m), EndedAt: at(m + 1), Commits: m})
		require.NoError(t, err)
		return ok
	}
	assert.False(t, finish(1), "never turned on")
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	assert.True(t, finish(5))
	assert.False(t, finish(5), "the same once more")
	assert.False(t, finish(4), "an older one")
	assert.True(t, finish(6))
	require.NoError(t, s.SetInterval(ctx, id, 1, 0, false))
	assert.False(t, finish(7), "turned off")
	require.NoError(t, s.SetInterval(ctx, id, 2, 7, false))
	assert.False(t, finish(7), "and on again: it began before")
	require.NoError(t, s.SetInterval(ctx, id, 3, 0, false))
	scan, err := s.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, 6, scan.Last.Commits)
	on, err := s.On(ctx)
	require.NoError(t, err)
	assert.Empty(t, on)
}

func TestMongo_AFindingIsStoredOnce(t *testing.T) {
	ctx, s, id := open(t)
	f := model.Finding{ProjectID: id, Repo: repo, SHA: "a", Rule: "exec", Path: "***", PathID: "p", Line: 3, FoundAt: time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)}
	next := f
	next.Line = 4
	require.NoError(t, s.AddFindings(ctx, nil))
	require.NoError(t, s.AddFindings(ctx, []model.Finding{f}))
	require.NoError(t, s.AddFindings(ctx, []model.Finding{f, next}), "the known one does not stop the new one")
	found, total, err := s.Findings(ctx, id, 1)
	require.NoError(t, err)
	assert.Equal(t, 2, total)
	assert.Len(t, found, 1)
	_, total, err = s.Findings(tenant.Set(ctx, "bob"), id, 1)
	require.NoError(t, err)
	assert.Zero(t, total)
}

func TestMongo_PassOnlyWhatTheLastScanCouldNotRead(t *testing.T) {
	ctx, s, id := open(t)
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	require.NoError(t, s.Move(ctx, id, 0, repo, "", "a"))
	require.NoError(t, s.Move(ctx, id, 0, "acme/site", "", "x"))
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	_, _, err := s.Finish(ctx, id, &model.Result{StartedAt: at, EndedAt: at, Problems: []model.Problem{{Repo: "acme/site", Why: "failed"}, {Repo: repo, Why: "too large", From: "a", Head: "c"}}})
	require.NoError(t, err)
	require.ErrorIs(t, s.Pass(ctx, id, repo, "a", "d"), secscan.ErrMoved, "a commit that no scan named")
	require.ErrorIs(t, s.Pass(ctx, id, "acme/site", "x", ""), secscan.ErrMoved)
	require.NoError(t, s.Pass(ctx, id, repo, "a", "c"))
	require.ErrorIs(t, s.Pass(ctx, id, repo, "a", "c"), secscan.ErrMoved, "twice")
	scan, err := s.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "c", scan.Checkpoint(repo))
	assert.Equal(t, "x", scan.Checkpoint("acme/site"))
	assert.False(t, scan.Last.Problems[0].Passed)
	assert.True(t, scan.Last.Problems[1].Passed)
	assert.False(t, scan.Passable(&scan.Last.Problems[1]))

	// A scan that began before the pass ends after it.
	_, _, err = s.Finish(ctx, id, &model.Result{StartedAt: at.Add(time.Hour), EndedAt: at.Add(time.Hour), Problems: []model.Problem{{Repo: repo, Why: "too large", From: "a", Head: "d"}}})
	require.NoError(t, err)
	scan, err = s.Get(ctx, id)
	require.NoError(t, err)
	assert.False(t, scan.Passable(&scan.Last.Problems[0]), "a button that could only be refused")
}

// The card was open when somebody turned the scan off in another tab.
func TestMongo_PassWhileTurnedOff(t *testing.T) {
	ctx, s, id := open(t)
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	require.NoError(t, s.Move(ctx, id, 0, repo, "", "a"))
	at := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	_, _, err := s.Finish(ctx, id, &model.Result{StartedAt: at, EndedAt: at, Problems: []model.Problem{{Repo: repo, Why: "too large", From: "a", Head: "c"}}})
	require.NoError(t, err)
	require.NoError(t, s.SetInterval(ctx, id, 1, 0, false))
	require.ErrorIs(t, s.Pass(ctx, id, repo, "a", "c"), secscan.ErrMoved)
	scan, err := s.Get(ctx, id)
	require.NoError(t, err)
	assert.Equal(t, "a", scan.Checkpoint(repo))
	assert.False(t, scan.Last.Problems[0].Passed)

	require.NoError(t, s.SetInterval(ctx, id, 2, 7, false))
	scan, err = s.Get(ctx, id)
	require.NoError(t, err)
	assert.True(t, scan.Passable(&scan.Last.Problems[0]), "the card offers it again")
	require.NoError(t, s.Pass(ctx, id, repo, "a", "c"))
}
