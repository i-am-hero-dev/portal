package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

var _ task.SubtaskRows = (*TaskService)(nil)

// subtaskRowStorage is the light read of the subtasks (the Mongo storage has it).
type subtaskRowStorage interface {
	FindSubtaskRows(ctx context.Context, parentID bson.ObjectID) ([]*model.Task, error)
}

// SubtaskRows implements task.SubtaskRows.
func (s *TaskService) SubtaskRows(ctx context.Context, parentID string) ([]*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(parentID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	if st, ok := s.storage.(subtaskRowStorage); ok {
		return st.FindSubtaskRows(ctx, oid)
	}
	return s.storage.FindByParentID(ctx, oid)
}
