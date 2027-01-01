package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
)

// Relaunch returns a live session's run with new credentials. A runner keeps
// none on disk, so after a restart it has nothing to start the agent with.
// They are given out only for a session that lost its agent, to the runner
// that holds its lease.
func (s *Runs) Relaunch(ctx context.Context, rn *model.Runner, runID string) (*model.Run, error) {
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return nil, runner.ErrRunNotFound
	}
	r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return nil, err
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || r.RetryBlock(false) != "" {
		return nil, runner.ErrRunNotFound
	}
	if r.LeaseEpoch <= 0 || runner.CheckLease(ctx, r) != nil {
		return nil, runner.ErrStaleEpoch
	}
	if err = s.stillActive(ctx, rn); err != nil {
		return nil, err
	}
	t, err := s.cfg.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return nil, err
	}
	data, fresh, err := s.freshCommitReview(ctx, r, t)
	if err != nil {
		return nil, err
	}
	if fresh {
		r.TaskData = data
	}
	s.issueToken(ctx, r, t)
	s.attachEndpoint(ctx, r, t)
	s.markSecrets(ctx, r)
	return r, nil
}
