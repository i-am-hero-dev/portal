// Package service — comment_move.go moves a task's comments to another
// task, so a merged duplicate's discussion stays readable on the target.
package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
)

// MoveToTask moves every comment of fromID onto toID. Both tasks must be
// visible to the caller (area scope), so a limited token cannot pull
// comments out of, or push them into, a task outside its areas.
func (s *CommentServiceImpl) MoveToTask(ctx context.Context, fromID, toID, fromKey string) (int64, error) {
	from, err := bson.ObjectIDFromHex(fromID)
	if err != nil {
		return 0, task.ErrTaskNotFound
	}
	to, err := bson.ObjectIDFromHex(toID)
	if err != nil {
		return 0, task.ErrTaskNotFound
	}
	for _, id := range []bson.ObjectID{from, to} {
		if err := s.checkTaskInScope(ctx, id); err != nil {
			return 0, err
		}
	}
	return s.storage.MoveToTask(ctx, from, to, fromKey)
}
