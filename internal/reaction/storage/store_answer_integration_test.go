//go:build integration

package storage_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Of a verdict and the end of its review one wins, in whatever order they come.
func TestStore_AVerdictAndTheEndOfItsReview(t *testing.T) {
	s, ctx := newStore(t), tenant.Set(t.Context(), "alice")
	a := reaction.Asked{Records: s}
	open := func(t *testing.T, accepted *time.Time) *reaction.Request {
		r, _, err := s.Request(ctx, &reaction.Record{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1", Repo: "acme/app", SHA: first, Review: tasktier.ReviewCodex, State: reaction.StateRequested})
		require.NoError(t, err)
		id := bson.NewObjectID()
		ok, err := s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: id, Session: "codex-a", AcceptedAt: accepted})
		require.NoError(t, err)
		require.True(t, ok)
		rs, err := a.Requests(ctx, r.TaskID)
		require.NoError(t, err)
		q := reaction.RequestOf(rs, id.Hex())
		require.True(t, q.Open)
		return q
	}
	t.Run("ended after the verdict was looked up", func(t *testing.T) {
		q := open(t, nil)
		ended, err := a.End(ctx, q.Record.TaskID, q.ID.Hex())
		require.NoError(t, err)
		require.NotNil(t, ended)
		now, err := a.Accept(ctx, q)
		require.NoError(t, err)
		assert.False(t, now.Open)
		assert.True(t, now.Cancelled)
	})
	t.Run("out of time after the verdict was looked up", func(t *testing.T) {
		q := open(t, nil)
		_, err := s.EndAttempt(ctx, q.Record.ID, q.ID, "no verdict")
		require.NoError(t, err)
		now, err := a.Accept(ctx, q)
		require.NoError(t, err)
		assert.False(t, now.Cancelled, "that verdict is an ordinary late one")
	})
	t.Run("the verdict was accepted", func(t *testing.T) {
		q := open(t, nil)
		now, err := a.Accept(ctx, q)
		require.NoError(t, err)
		require.True(t, now.Open)
		_, err = a.End(ctx, q.Record.TaskID, q.ID.Hex())
		require.ErrorIs(t, err, reaction.ErrVerdictComes)
		now, err = a.Accept(ctx, q)
		require.NoError(t, err)
		assert.True(t, now.Open, "the reviewer may post again at once")
	})
	t.Run("accepted, and the hub stopped before it was stored", func(t *testing.T) {
		at := utc.Now().Add(-2 * time.Minute)
		q := open(t, &at)
		ended, err := a.End(ctx, q.Record.TaskID, q.ID.Hex())
		require.NoError(t, err)
		assert.NotNil(t, ended)
	})
}

// The commit of a review is replaced, and is the current one again later. A review that
// somebody ended in between stays cancelled, and a late verdict of it finds its request.
func TestStore_AnEndedReviewOfAReplacedRecord(t *testing.T) {
	s, ctx := newStore(t), tenant.Set(t.Context(), "alice")
	a, task := reaction.Asked{Records: s}, bson.NewObjectID()
	ask := func() *reaction.Record {
		r, _, err := s.Request(ctx, &reaction.Record{TaskID: task, TaskKey: "DEMO-1", Repo: "acme/app", SHA: first, Review: tasktier.ReviewCodex, State: reaction.StateRequested})
		require.NoError(t, err)
		return r
	}
	find := func(id bson.ObjectID) (byID, bySession *reaction.Request) {
		rs, err := a.Requests(ctx, task)
		require.NoError(t, err)
		bySession, several := reaction.RequestTo(rs, "codex-a")
		require.False(t, several)
		return reaction.RequestOf(rs, id.Hex()), bySession
	}
	r, id := ask(), bson.NewObjectID()
	_, err := s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: id, Session: "codex-a"})
	require.NoError(t, err)
	require.NoError(t, s.Retire(ctx, task, "acme/app", []string{second}))
	ended, err := a.End(ctx, task, id.Hex())
	require.NoError(t, err)
	assert.Nil(t, ended, "nobody waited for it any more")
	q, _ := find(id)
	require.True(t, q.Cancelled)

	assert.Empty(t, ask().Attempts, "it counts again and has new reviewers")
	q, same := find(id)
	require.NotNil(t, q)
	assert.True(t, q.Cancelled && !q.Open)
	assert.Equal(t, id, same.ID)
	now, err := a.Accept(ctx, q)
	require.NoError(t, err)
	assert.True(t, now.Cancelled && now.Replaced)

	next := bson.NewObjectID()
	ok, err := s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: next, Session: "codex-a"})
	require.NoError(t, err)
	require.True(t, ok)
	_, same = find(id)
	assert.Equal(t, next, same.ID)
	assert.True(t, same.Open)
}
