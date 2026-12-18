package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/tags"
)

// IsCheckTask reports whether the task is tagged for the read-only check
// pipeline. The task page names its Run button after it: "Run agent" on
// such a task would promise work the run never does. A bad pipeline tag
// reads as false; starting the run reports that error.
func (s *Runs) IsCheckTask(ctx context.Context, taskID bson.ObjectID) (bool, error) {
	t, err := s.cfg.Tasks.GetByID(ctx, taskID.Hex())
	if err != nil {
		return false, err
	}
	p, perr := tags.RunPipeline(t)
	return perr == nil && p == tags.ReadOnlyPipeline, nil
}
