package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// HeldInProject returns the tasks of the project that are on hold, with only id,
// key, title and status. The caller has already checked access to the project;
// the storage scopes the tasks to the tenant and the session's areas.
func (s *TaskService) HeldInProject(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error) {
	st, ok := s.storage.(interface {
		FindHeld(ctx context.Context, projectID bson.ObjectID) ([]*model.Task, error)
	})
	if !ok {
		return nil, errors.New("this storage cannot list tasks on hold")
	}
	return st.FindHeld(ctx, projectID)
}
