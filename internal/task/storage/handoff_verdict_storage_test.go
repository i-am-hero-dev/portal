//go:build integration

package storage_test

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// Only the write that ends a review leaves its verdict on the record, and a start that has
// not seen that verdict is refused: it may have judged the commit meanwhile.
func (s *TaskStorageSuite) TestHandoff_TheVerdictThatEndsAReviewGatesTheNextStart() {
	ctx := tenantCtx("tenant-verdict-commit")
	t := s.newTask("tenant-verdict-commit", "VC-1", bson.NewObjectID())
	s.Require().NoError(s.store.Create(ctx, t))
	first := reviewHold(handoffNow.Add(time.Hour))
	ok, err := s.store.SetReviewHold(ctx, t.ID, first, nil, handoffNow)
	s.Require().NoError(err)
	s.Require().True(ok)

	won := &model.VerdictCommit{ReviewID: first.ID, CommentID: bson.NewObjectID(), SHA: first.SHA}
	for want, by := range []*model.VerdictCommit{won, {ReviewID: first.ID, CommentID: bson.NewObjectID(), SHA: first.SHA}} {
		ok, err = s.store.ClearReviewHold(ctx, t.ID, first.ID, by)
		s.Require().NoError(err)
		s.Equal(want == 0, ok, "one of two verdicts ends the review")
	}
	got, err := s.store.FindByID(ctx, t.ID)
	s.Require().NoError(err)
	s.Equal(won, got.VerdictCommit)
	s.Require().Len(got.StartedReviews, 1)

	for _, tc := range []struct {
		seen *model.VerdictCommit
		ok   bool
	}{{nil, false}, {won, true}} {
		ok, err = s.store.SetReviewHold(ctx, t.ID, reviewHold(handoffNow.Add(time.Hour)), tc.seen, handoffNow)
		s.Require().NoError(err)
		s.Equal(tc.ok, ok)
	}
}
