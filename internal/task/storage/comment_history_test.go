//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"
)

// A long history comes back whole: an answer behind 100 other comments is still seen.
func (s *CommentStorageSuite) TestFindByTaskID_ALongHistoryIsNotCut() {
	ctx, taskID := commentCtx("t1"), bson.NewObjectID()
	for range 120 {
		s.Require().NoError(s.store.Create(ctx, s.newComment("t1", taskID)))
	}
	comments, err := s.store.FindByTaskID(ctx, taskID)
	s.Require().NoError(err)
	s.Len(comments, 120)
}
