package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/repair"
	"iamhero.dev/internal/repair/model"
	"iamhero.dev/pkg/tenant"
)

// errHeadLeft is the ErrRevoked of a lane that another try marked left meanwhile.
var errHeadLeft = fmt.Errorf("the pull request left the head: %w", repair.ErrRevoked)

// Authorize is asked by the runner that leased the run, right before it starts the agent.
// Three writes, each fenced: the run (its lease epoch; this also ends the chance of a
// requeue), the lane (made to started: only its own run), then the grant on the
// task, which every claim, hold and move out of review since it was given has removed. A retry after a lost answer finds its own writes.
// repair.ErrRevoked: the runner must not start; the lane ends when its run does.
func (s *Service) Authorize(ctx context.Context, tenantID string, runID, runnerID bson.ObjectID, epoch int64) error {
	ctx = tenant.Set(ctx, tenantID)
	l, err := s.cfg.Lanes.ByRun(ctx, tenantID, runID)
	if errors.Is(err, repair.ErrNotFound) {
		return repair.ErrRevoked
	}
	if err != nil {
		return err
	}
	now := s.now()
	if ok, err := s.cfg.Runs.AuthorizeExec(ctx, tenantID, runID, runnerID, epoch, now); err != nil || !ok {
		return orRevoked(err)
	}
	if l.Phase != model.Started {
		moved, err := s.cfg.Lanes.Move(ctx, l, []string{model.Made}, model.Started)
		if err != nil {
			return err
		}
		if !moved {
			if l, err = s.cfg.Lanes.ByRun(ctx, tenantID, runID); err != nil {
				return err
			}
			if l.Left {
				return errHeadLeft
			}
			if l.Phase != model.Started {
				return repair.ErrRevoked
			}
		}
	}
	ok, err := s.cfg.Tasks.StartRepair(ctx, l.TaskID, runID, now)
	if err != nil || !ok {
		return orRevoked(err)
	}
	return nil
}

func orRevoked(err error) error {
	if err != nil {
		return err
	}
	return repair.ErrRevoked
}
