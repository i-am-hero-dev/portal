//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
)

// Several tell the end of one run at once, each with the comment id of that run.
func (s *CommentStorageSuite) TestCreate_OneIDAtTheSameMoment() {
	ctx, id, taskID := commentCtx("t1"), bson.NewObjectID(), bson.NewObjectID()
	errs := make(chan error, 8)
	for range cap(errs) {
		go func() {
			c := s.newComment("t1", taskID)
			c.ID = id
			errs <- s.store.Create(ctx, c)
		}()
	}
	stored := 0
	for range cap(errs) {
		if err := <-errs; err == nil {
			stored++
		} else {
			s.Require().ErrorIs(err, task.ErrCommentExists)
		}
	}
	s.Equal(1, stored)
	comments, err := s.store.FindByTaskID(ctx, taskID)
	s.Require().NoError(err)
	s.Len(comments, 1)
}
