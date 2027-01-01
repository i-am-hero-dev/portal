package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
)

// DoneInProject returns the project's tasks finished in [from, to), newest
// first, with only id, key, title and completion time. The caller has already
// checked access to the project; the storage scopes the tasks to the tenant
// and the session's areas.
func (s *TaskService) DoneInProject(ctx context.Context, projectID bson.ObjectID, from, to time.Time) ([]*model.Task, error) {
	st, ok := s.storage.(interface {
		FindDoneInProject(ctx context.Context, projectID bson.ObjectID, from, to time.Time) ([]*model.Task, error)
	})
	if !ok {
		return nil, errors.New("this storage cannot list done tasks")
	}
	return st.FindDoneInProject(ctx, projectID, from, to)
}
