//go:build integration

package storage_test

import "go.mongodb.org/mongo-driver/v2/bson"

// TestMoveToTask: live comments move and are marked with the source key, a
// deleted one stays, another tenant's comment is untouched, and a second
// merge keeps the first origin.
func (s *CommentStorageSuite) TestMoveToTask() {
	ctx := commentCtx("t1")
	dup, target, next := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()

	live := s.newComment("t1", dup)
	s.Require().NoError(s.store.Create(ctx, live))
	gone := s.newComment("t1", dup)
	s.Require().NoError(s.store.Create(ctx, gone))
	s.Require().NoError(s.store.SoftDelete(ctx, gone.ID))
	other := s.newComment("t2", dup)
	s.Require().NoError(s.store.Create(commentCtx("t2"), other))

	n, err := s.store.MoveToTask(ctx, dup, target, "HERO-2")
	s.Require().NoError(err)
	s.Equal(int64(1), n)

	moved, err := s.store.FindByTaskID(ctx, target)
	s.Require().NoError(err)
	s.Require().Len(moved, 1)
	s.Equal(live.ID, moved[0].ID)
	s.Equal("HERO-2", moved[0].MergedFrom)

	left, err := s.store.FindByTaskID(commentCtx("t2"), dup)
	s.Require().NoError(err)
	s.Len(left, 1, "another tenant's comment must not move")

	// target merged again: the comment keeps the task it was written on.
	_, err = s.store.MoveToTask(ctx, target, next, "HERO-1")
	s.Require().NoError(err)
	again, err := s.store.FindByTaskID(ctx, next)
	s.Require().NoError(err)
	s.Require().Len(again, 1)
	s.Equal("HERO-2", again[0].MergedFrom)
}
