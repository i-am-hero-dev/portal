package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// SubtaskSessionRefs supplies only the subtask keys and IDs the sheet can show.
func (s *TaskService) SubtaskSessionRefs(ctx context.Context, parent bson.ObjectID, limit int) ([]*model.Task, error) {
	if limit <= 0 {
		return nil, nil
	}
	type refStorage interface {
		FindSubtaskSessionRefs(context.Context, bson.ObjectID, int) ([]*model.Task, error)
	}
	if storage, ok := s.storage.(refStorage); ok {
		return storage.FindSubtaskSessionRefs(ctx, parent, limit)
	}
	items, err := s.storage.FindByParentID(ctx, parent)
	return items[:min(len(items), limit)], err
}
