package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

func (s *Runs) StopHostedTask(ctx context.Context, taskID bson.ObjectID) error {
	r, err := s.cfg.Runs.StopHostedTask(ctx, tenant.MustGet(ctx), taskID)
	if err != nil || r == nil {
		return err
	}
	// Stop task-scoped MCP writes as soon as the task changes, independently
	// of the runner's connection. Cleanup still requires the original lease.
	if s.tokens != nil && needsToken(r) {
		if err := s.tokens.RevokeRun(ctx, r.TenantID, r.ID.Hex()); err != nil {
			return err
		}
		s.releaseRunClaim(ctx, r)
		if err := s.cfg.Runs.Set(ctx, r.TenantID, r.ID, bson.D{{Key: "tokenState", Value: model.TokenRevoked}}); err != nil {
			return err
		}
		r.TokenState = model.TokenRevoked
	}
	s.signal(ctx, r)
	return nil
}

func deliveryAllowed(ctx context.Context, store runner.RunStorage, r *model.Run) error {
	if r.TaskStop {
		return errx.Conflict("session is stopping")
	}
	if r.KeeperSession {
		due, err := store.HostedStopDue(ctx, r)
		if err != nil {
			return err
		}
		if due {
			return errx.Conflict("task changed: session is stopping")
		}
	}
	return nil
}
