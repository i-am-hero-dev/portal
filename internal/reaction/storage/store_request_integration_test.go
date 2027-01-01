//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The first text of an attempt stays: a second worker gets it and sends the same.
func TestMongo_KeepRequest(t *testing.T) {
	s, ctx, run := newStore(t), tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	r, _, err := s.Request(ctx, request(bson.NewObjectID(), first, tasktier.ReviewCodex, tasktier.HoldsBoth))
	require.NoError(t, err)
	_, err = s.AddAttempt(ctx, r.ID, 0, &reaction.Attempt{RunID: run, KeepsRequest: true})
	require.NoError(t, err)

	for _, text := range []string{"with a note", "without one"} {
		kept, kerr := s.KeepRequest(ctx, r.ID, run, text)
		require.NoError(t, kerr)
		assert.Equal(t, "with a note", kept)
	}
	_, err = s.KeepRequest(ctx, r.ID, bson.NewObjectID(), "another run")
	assert.ErrorIs(t, err, reaction.ErrNotWaiting)
	_, err = s.KeepRequest(tenant.Set(t.Context(), "bob"), r.ID, run, "another tenant")
	assert.Error(t, err)
}

// An attempt or a review that is over stores no request and gives none back.
func TestMongo_KeepRequest_OnlyWhileWaiting(t *testing.T) {
	s, ctx := newStore(t), tenant.Set(t.Context(), "alice")
	for name, end := range map[string]func(r *reaction.Record, run bson.ObjectID) error{
		"the attempt ended": func(r *reaction.Record, run bson.ObjectID) error {
			_, err := s.EndAttempt(ctx, r.ID, run, "it is gone")
			return err
		},
		"cancelled": func(r *reaction.Record, run bson.ObjectID) error {
			_, err := s.Cancel(ctx, r.ID, run, "end_review")
			return err
		},
		"a verdict": func(r *reaction.Record, run bson.ObjectID) error {
			_, err := s.Settle(ctx, r.ID, run, &taskmodel.Review{Verdict: taskmodel.ReviewOK}, 1, false, utc.Now())
			return err
		},
		"a newer commit": func(r *reaction.Record, _ bson.ObjectID) error {
			return s.Retire(ctx, r.TaskID, r.Repo, []string{second})
		},
		"given up": func(r *reaction.Record, run bson.ObjectID) error {
			_, err := s.GiveUp(ctx, r.ID, run, reaction.StateFailed, "no reviewer")
			return err
		},
	} {
		for _, stored := range []bool{false, true} {
			r, run := asked(ctx, t, s, request(bson.NewObjectID(), first, tasktier.ReviewCodex, tasktier.HoldsBoth))
			if stored {
				_, err := s.KeepRequest(ctx, r.ID, run, "in time")
				require.NoError(t, err, name)
			}
			require.NoError(t, end(r, run), name)
			_, err := s.KeepRequest(ctx, r.ID, run, "too late")
			assert.ErrorIs(t, err, reaction.ErrNotWaiting, "%s, stored %t", name, stored)
		}
	}
}

// A record that a newer commit replaced and that counts again stores a stale field of false.
func TestMongo_KeepRequest_OfARecordThatCountsAgain(t *testing.T) {
	s, ctx, task := newStore(t), tenant.Set(t.Context(), "alice"), bson.NewObjectID()
	old, _, err := s.Request(ctx, request(task, first, tasktier.ReviewCodex, tasktier.HoldsBoth))
	require.NoError(t, err)
	require.NoError(t, s.Retire(ctx, task, old.Repo, []string{second}))
	r, run := asked(ctx, t, s, request(task, first, tasktier.ReviewCodex, tasktier.HoldsBoth))
	require.Equal(t, old.ID, r.ID)

	kept, err := s.KeepRequest(ctx, r.ID, run, "asked again")

	require.NoError(t, err)
	assert.Equal(t, "asked again", kept)
}

// asked is the record of the request with one open attempt.
func asked(ctx context.Context, t *testing.T, s *reaction.Store, in *reaction.Record) (*reaction.Record, bson.ObjectID) {
	t.Helper()
	r, _, err := s.Request(ctx, in)
	require.NoError(t, err)
	run := bson.NewObjectID()
	added, err := s.AddAttempt(ctx, r.ID, len(r.Attempts), &reaction.Attempt{RunID: run, KeepsRequest: true})
	require.NoError(t, err)
	require.True(t, added)
	return r, run
}
