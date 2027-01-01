package service

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

// DeferredInProject returns up to limit open tasks of the project that a
// defer date still hides, the next one to come back first, with only id, key,
// title, date and reason. The caller has already checked access to the
// project; the storage scopes the tasks to the tenant and the session's areas.
func (s *TaskService) DeferredInProject(ctx context.Context, projectID bson.ObjectID, limit int) ([]*model.Task, error) {
	st, ok := s.storage.(interface {
		FindDeferredInProject(ctx context.Context, projectID bson.ObjectID, now time.Time, limit int) ([]*model.Task, error)
	})
	if !ok {
		return nil, errors.New("this storage cannot list deferred tasks")
	}
	return st.FindDeferredInProject(ctx, projectID, utc.Now(), limit)
}
