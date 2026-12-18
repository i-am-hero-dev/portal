//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"

	"iamhero.dev/internal/limitwarn"
	"iamhero.dev/internal/limitwarn/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func newStore(t *testing.T) *storage.Mongo {
	t.Helper()
	s, _ := newStoreAndColl(t)
	return s
}

// newStoreAndColl also returns the raw collection, to plant records the way an
// older version wrote them.
func newStoreAndColl(t *testing.T) (*storage.Mongo, *mongo.Collection) {
	t.Helper()
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := mg.NewSessionBuilder(container.URI, "test_limit_pushes")
	require.NoError(t, ses.Connect(context.Background()))
	t.Cleanup(func() { _ = ses.Client().Disconnect(context.Background()) })
	s := storage.New(ses)
	require.NoError(t, s.EnsureIndexes(context.Background()))
	return s, ses.Collection("claude_limit_pushes")
}

// The claim is taken once: a second claim of the same profile loses, whether
// it saw no record or a stale one; a profile, runner or tenant of its own has
// its own record.
func TestMongo_Claim_OnlyOneWins(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	c1 := limitwarn.PushState{Token: "c1", State: limitwarn.StateSending, TenantID: "t1", RunnerID: "r1", Profile: "work", ResetsAt: at.Add(72 * time.Hour), RunsOutAt: at.Add(24 * time.Hour), PushedAt: at}

	got, err := s.Get(ctx, "t1", "r1", "work")
	require.NoError(t, err)
	require.Nil(t, got)
	won, err := s.Claim(ctx, nil, &c1)
	require.NoError(t, err)
	require.True(t, won)
	won, err = s.Claim(ctx, nil, &c1)
	require.NoError(t, err)
	require.False(t, won, "a second sweep that saw no record loses")

	require.NoError(t, s.MarkSent(ctx, &c1))
	got, err = s.Get(ctx, "t1", "r1", "work")
	require.NoError(t, err)
	require.Equal(t, limitwarn.StateSent, got.State)

	// A resend replaces the sent record; a sweep holding the old copy loses.
	c2 := c1
	c2.Token = "c2"
	c2.RunsOutAt, c2.PushedAt = at.Add(6*time.Hour), at.Add(time.Hour)
	won, err = s.Claim(ctx, got, &c2)
	require.NoError(t, err)
	require.True(t, won)
	won, err = s.Claim(ctx, got, &c2)
	require.NoError(t, err)
	require.False(t, won, "the record is no longer the one that was read")

	for _, k := range [][3]string{{"t1", "r1", "personal"}, {"t1", "r2", "work"}, {"t2", "r1", "work"}} {
		other, err := s.Get(ctx, k[0], k[1], k[2])
		require.NoError(t, err)
		require.Nil(t, other, k)
	}
}

// A failed push gives the claim back: the record is removed (no earlier push)
// or the earlier one restored; a record someone else claimed since is left alone.
func TestMongo_Release_RemovesOrRestores(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	c1 := limitwarn.PushState{Token: "c1", State: limitwarn.StateSending, TenantID: "t1", RunnerID: "r1", Profile: "work", ResetsAt: at.Add(72 * time.Hour), RunsOutAt: at.Add(24 * time.Hour), PushedAt: at}

	won, err := s.Claim(ctx, nil, &c1)
	require.NoError(t, err)
	require.True(t, won)
	require.NoError(t, s.Release(ctx, nil, &c1))
	got, err := s.Get(ctx, "t1", "r1", "work")
	require.NoError(t, err)
	require.Nil(t, got, "no earlier push: the claim is gone")

	sent := c1
	sent.State = limitwarn.StateSent
	won, err = s.Claim(ctx, nil, &sent)
	require.NoError(t, err)
	require.True(t, won)
	c2 := c1
	c2.Token = "c2"
	c2.RunsOutAt, c2.PushedAt = at.Add(6*time.Hour), at.Add(time.Hour)
	won, err = s.Claim(ctx, &sent, &c2)
	require.NoError(t, err)
	require.True(t, won)
	require.NoError(t, s.Release(ctx, &sent, &c2))
	got, err = s.Get(ctx, "t1", "r1", "work")
	require.NoError(t, err)
	require.Equal(t, limitwarn.StateSent, got.State)
	require.Equal(t, at.Add(24*time.Hour), got.RunsOutAt.UTC(), "the earlier record is back")
}

// Two claims in the same millisecond are told apart by their token: the old
// sender's release and mark do not touch the newer claim.
func TestMongo_SameMillisecondClaims_OldReleaseLeavesTheNewClaim(t *testing.T) {
	s := newStore(t)
	ctx := context.Background()
	at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
	a := limitwarn.PushState{Token: "a", State: limitwarn.StateSending, TenantID: "t1", RunnerID: "r1", Profile: "work", ResetsAt: at.Add(72 * time.Hour), RunsOutAt: at.Add(40 * time.Hour), PushedAt: at}
	b := a
	b.Token, b.RunsOutAt = "b", at.Add(10*time.Hour)

	won, err := s.Claim(ctx, nil, &a)
	require.NoError(t, err)
	require.True(t, won)
	prev, err := s.Get(ctx, "t1", "r1", "work")
	require.NoError(t, err)
	won, err = s.Claim(ctx, prev, &b)
	require.NoError(t, err)
	require.True(t, won)

	require.NoError(t, s.Release(ctx, nil, &a), "the old sender's push failed late")
	require.NoError(t, s.MarkSent(ctx, &a))
	got, err := s.Get(ctx, "t1", "r1", "work")
	require.NoError(t, err)
	require.NotNil(t, got, "the new claim is still there")
	require.Equal(t, "b", got.Token)
	require.Equal(t, limitwarn.StateSending, got.State)
	require.Equal(t, at.Add(10*time.Hour), got.RunsOutAt.UTC())
}

// A record written before tokens existed (the shipped version had a state but no
// token; an older one had neither) can be replaced by a claim: after a deploy it
// must not block the profile's pushes until it expires.
func TestMongo_Claim_TakesALegacyRecordWithoutToken(t *testing.T) {
	for _, withState := range []bool{true, false} {
		s, coll := newStoreAndColl(t)
		ctx := context.Background()
		at := time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)
		doc := bson.D{{Key: "tenantID", Value: "t1"}, {Key: "runnerID", Value: "r1"}, {Key: "profile", Value: "work"},
			{Key: "resetsAt", Value: at.Add(72 * time.Hour)}, {Key: "runsOutAt", Value: at.Add(40 * time.Hour)}, {Key: "pushedAt", Value: at}}
		if withState {
			doc = append(doc, bson.E{Key: "state", Value: limitwarn.StateSent})
		}
		_, err := coll.InsertOne(ctx, doc)
		require.NoError(t, err)

		prev, err := s.Get(ctx, "t1", "r1", "work")
		require.NoError(t, err)
		require.NotNil(t, prev)
		require.Empty(t, prev.Token)

		next := limitwarn.PushState{Token: "new", State: limitwarn.StateSending, TenantID: "t1", RunnerID: "r1", Profile: "work", ResetsAt: at.Add(72 * time.Hour), RunsOutAt: at.Add(10 * time.Hour), PushedAt: at.Add(time.Hour)}
		won, err := s.Claim(ctx, prev, &next)
		require.NoError(t, err)
		require.True(t, won, "withState=%v: the legacy record is taken", withState)
		won, err = s.Claim(ctx, prev, &next)
		require.NoError(t, err)
		require.False(t, won, "and only once")

		// A failed push restores the legacy record, and it can be claimed again.
		require.NoError(t, s.Release(ctx, prev, &next))
		again, err := s.Get(ctx, "t1", "r1", "work")
		require.NoError(t, err)
		require.Empty(t, again.Token)
		won, err = s.Claim(ctx, again, &next)
		require.NoError(t, err)
		require.True(t, won, "the restored legacy record is still claimable")
	}
}
