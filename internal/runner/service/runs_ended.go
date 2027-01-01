package service

import (
	"context"
	"errors"
	"slices"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// EndedRuns returns those of runIDs that are runs of this runner and never live again.
// An unknown run is not one of them: the runner removes what it has of an ended run.
func (s *Runs) EndedRuns(ctx context.Context, rn *model.Runner, runIDs []string) ([]string, error) {
	over := []string{model.RunCleaned, model.RunFailed, model.RunCancelled}
	var ended []string
	for _, runID := range runIDs {
		id, err := bson.ObjectIDFromHex(runID)
		if err != nil {
			continue
		}
		r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
		if errors.Is(err, runner.ErrRunNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if r.RunnerID != nil && *r.RunnerID == rn.ID && slices.Contains(over, r.State) {
			ended = append(ended, runID)
		}
	}
	return ended, nil
}
