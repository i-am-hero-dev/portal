//go:build integration

package storage

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
)

// faulty is s on a connection whose writes can fail.
func faulty(t *testing.T, s *Mongo) (*Mongo, *faults.Mongo) {
	t.Helper()
	db := faults.NewMongo(t, dockermongo.SharedURI(t), s.scans.Database().Name())
	return New(db.Session()), db
}

func TestMongo_AMoveThatFailsOrLosesItsAnswer(t *testing.T) {
	ctx, s, id := open(t)
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	f, db := faulty(t, s)
	at := func() string {
		scan, err := s.Get(ctx, id)
		require.NoError(t, err)
		return scan.Checkpoint(repo)
	}
	step := func(from, to string) {
		db.Fail(s.scans.Name(), 1)
		require.ErrorIs(t, f.Move(ctx, id, 0, repo, from, to), faults.ErrInjected)
		assert.Equal(t, from, at(), "nothing was written")
		db.LoseAnswer(s.scans.Name(), 1)
		require.Error(t, f.Move(ctx, id, 0, repo, from, to))
		assert.Equal(t, to, at(), "it was written")
		require.NoError(t, f.Move(ctx, id, 0, repo, from, to), "the next try finds it done")
		assert.Equal(t, to, at())
	}
	step("", "a")
	step("a", "b")
}

func TestMongo_AResultWhoseAnswerWasLost(t *testing.T) {
	ctx, s, id := open(t)
	require.NoError(t, s.SetInterval(ctx, id, 0, 7, false))
	f, db := faulty(t, s)
	db.LoseAnswer(s.scans.Name(), 1)
	_, stored, err := f.Finish(ctx, id, &model.Result{StartedAt: readAt, EndedAt: readAt.Add(time.Minute), Commits: 1})
	require.Error(t, err)
	assert.False(t, stored)
	got, stored, err := f.Finish(ctx, id, &model.Result{StartedAt: readAt, EndedAt: readAt.Add(time.Hour), Commits: 2})
	require.NoError(t, err)
	assert.False(t, stored)
	require.NotNil(t, got)
	assert.Equal(t, 1, got.Commits, "of the first try")
	assert.True(t, readAt.Add(time.Minute).Equal(got.EndedAt))
}

func TestMongo_ANoteWhoseAnswerWasLost(t *testing.T) {
	ctx, s, id := open(t)
	f, db := faulty(t, s)
	db.LoseAnswer(s.reads.Name(), 1)
	require.Error(t, f.Answered(ctx, id, repo, "a", &model.Answer{Call: call(readAt, 1), Part: "p1"}))
	db.LoseAnswer(s.reads.Name(), 1)
	require.Error(t, f.CommitRead(ctx, id, repo, "a", readAt))
	got, err := f.ReadOf(ctx, id, repo, "a")
	require.NoError(t, err)
	assert.Equal(t, []string{"p1"}, got.Parts, "the next try sees that it was paid")
	assert.Len(t, got.Calls, 1)
	assert.NotNil(t, got.DoneAt)
}
