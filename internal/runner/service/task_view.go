package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// ListByTask lists the task's last runs, each as the caller may see it.
func (s *Runs) ListByTask(ctx context.Context, taskID bson.ObjectID) ([]*model.Run, error) {
	rs, err := s.cfg.Runs.ListByTask(ctx, taskID, taskRuns)
	for i := range rs {
		rs[i] = rs[i].SeenBy(caller(ctx))
	}
	return rs, err
}
