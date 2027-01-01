//go:build integration

package storage_test

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// The verdict of a review that somebody else started ends a record that waits, once, and
// none that a newer commit replaced.
func (s *StoreSuite) TestStore_Take() {
	ctx, at := tenant.Set(context.Background(), "tenant-"+bson.NewObjectID().Hex()), utc.Now().Truncate(time.Millisecond)
	asked := func() bson.ObjectID {
		r, isNew, err := s.store.Request(ctx, request(bson.NewObjectID(), first, tasktier.ReviewCheck, tasktier.HoldsNone))
		s.Require().NoError(err)
		s.Require().True(isNew)
		return r.ID
	}
	take := func(id bson.ObjectID, verdict string) bool {
		ok, err := s.store.Take(ctx, id, &taskmodel.Review{Verdict: verdict, SHA: first}, at)
		s.Require().NoError(err)
		return ok
	}
	for verdict, state := range map[string]string{taskmodel.ReviewOK: reaction.StateOK, taskmodel.ReviewBack: reaction.StateBack} {
		id := asked()
		s.Require().True(take(id, verdict))
		got, err := s.store.Get(ctx, id)
		s.Require().NoError(err)
		s.Equal(state, got.State)
		s.True(got.Taken)
		s.Empty(got.Attempts, "nobody was asked")
		s.Require().NotNil(got.EndedAt)
		s.True(got.EndedAt.Equal(at), "it ended when the verdict was given")

		s.False(take(id, taskmodel.ReviewOK), "it has its verdict")
		got, err = s.store.Get(ctx, id)
		s.Require().NoError(err)
		s.Equal(verdict, got.Verdict.Verdict)
	}
	stale := asked()
	s.Require().NoError(s.store.Drop(ctx, stale))
	s.False(take(stale, taskmodel.ReviewOK))
}
