//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
)

// A newer commit that comes before the accept of a verdict, or between the accept and its
// settling, is told to the caller: the verdict settles nothing.
func TestStore_AVerdictOnAReplacedCommit(t *testing.T) {
	for name, early := range map[string]bool{"before the accept": true, "after the accept": false} {
		t.Run(name, func(t *testing.T) {
			s, task, run := newStore(t), bson.NewObjectID(), bson.NewObjectID()
			ctx := tenant.Set(t.Context(), "alice")
			a := reaction.Asked{Records: s, Verdicts: &reaction.Verdicts{Store: s, Log: zap.NewNop(), Wake: func(context.Context, bson.ObjectID) error { return nil }}}
			r, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCodex, tasktier.HoldsBoth))
			require.NoError(t, err)
			_, err = s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: run, Session: "codex-a"})
			require.NoError(t, err)
			rs, err := a.Requests(ctx, task)
			require.NoError(t, err)
			q := reaction.RequestOf(rs, run.Hex())
			require.NotNil(t, q)
			replace := func() { require.NoError(t, s.Retire(ctx, task, r.Repo, []string{second})) }
			if early {
				replace()
			}
			taken, err := a.Accept(ctx, q)
			require.NoError(t, err)
			assert.Equal(t, early, taken.Replaced)
			if early {
				return
			}
			replace()
			err = a.Settle(ctx, taken, &taskmodel.Review{Verdict: taskmodel.ReviewBack}, 0)
			require.ErrorIs(t, err, reaction.ErrReplaced)
		})
	}
}

// The commit is replaced and comes back between the end of the last reviewer and the give
// up: its attempts are put aside, and the record that was asked again keeps waiting.
func TestStore_GiveUpAfterTheCommitCameBack(t *testing.T) {
	s, task, run := newStore(t), bson.NewObjectID(), bson.NewObjectID()
	ctx := tenant.Set(t.Context(), "alice")
	asked := request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth)
	r, _, err := s.Request(ctx, asked)
	require.NoError(t, err)
	_, err = s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: run})
	require.NoError(t, err)
	_, err = s.EndAttempt(ctx, r.ID, run, "no verdict")
	require.NoError(t, err)
	require.NoError(t, s.Retire(ctx, task, r.Repo, []string{second}))
	ok, err := s.GiveUp(ctx, r.ID, run, reaction.StateFailed, "late")
	require.NoError(t, err)
	assert.False(t, ok, "replaced, it may still come back")
	_, _, err = s.Request(ctx, request(task, first, tasktier.ReviewCheck, tasktier.HoldsBoth))
	require.NoError(t, err)

	ok, err = s.GiveUp(ctx, r.ID, run, reaction.StateFailed, "late")
	require.NoError(t, err)
	assert.False(t, ok, "its reviewer was put aside")
	again := bson.NewObjectID()
	_, err = s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: again})
	require.NoError(t, err)
	ok, err = s.GiveUp(ctx, r.ID, again, reaction.StateFailed, "no verdict")
	require.NoError(t, err)
	assert.True(t, ok)
}
