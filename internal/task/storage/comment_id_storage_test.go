//go:build integration

package storage_test

import (
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// A comment whose id the caller chose is stored once, so of two callers who ask the same
// question only one writes it.
func (s *CommentStorageSuite) TestCreateComment_AnIDIsTakenOnce() {
	ctx, id := tenantCtx("tenant-comment-id"), bson.NewObjectID()
	comment := func() *model.Comment {
		return &model.Comment{ID: id, TenantID: "tenant-comment-id", TaskID: bson.NewObjectID(), Type: model.CommentDecision, Body: "go on?"}
	}
	s.Require().NoError(s.store.Create(ctx, comment()))
	s.Require().ErrorIs(s.store.Create(ctx, comment()), task.ErrCommentExists)
}
