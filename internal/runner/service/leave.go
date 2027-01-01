package service

import (
	"context"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/logctx"
)

// Members tells who belongs to a tenant (tenants.Service).
type Members interface {
	IsMember(ctx context.Context, tenantID, userID string) (bool, error)
}

// SetMembers makes a machine paired in a shared tenant work there only while
// its owner belongs to the tenant.
func (s *Service) SetMembers(m Members) { s.members = m }

// ofMember returns runner.ErrInvalidToken for the machine of a person who left.
func (s *Service) ofMember(ctx context.Context, r *model.Runner) error {
	if s.members == nil || r.Owner() == r.TenantID {
		return nil
	}
	ok, err := s.members.IsMember(ctx, r.TenantID, r.Owner())
	if err != nil {
		return err
	}
	if !ok {
		return runner.ErrInvalidToken
	}
	return nil
}

// OwnerLeft is why the runs of a person who left the tenant ended.
const OwnerLeft = "its owner is no longer a member of this tenant"

// EndOwner ends the live runs of the person in ctx in the tenant in ctx, the
// queued ones too. An error leaves some of them; calling again goes on.
func (s *Runs) EndOwner(ctx context.Context, live LiveRuns) (int, error) {
	rs, err := live.LiveOfOwner(ctx)
	if err != nil {
		return 0, err
	}
	for _, r := range rs {
		s.end(ctx, r, OwnerLeft)
	}
	left, err := live.LiveOfOwner(ctx)
	if err != nil {
		return 0, err
	}
	if len(left) > 0 {
		logctx.L(ctx, s.cfg.Log).Warn("runs of a person who left are still live", zap.Int("runs", len(left)))
		return len(rs) - len(left), runner.ErrStillLive
	}
	return len(rs), nil
}

// LiveRuns lists the live runs of the person in ctx.
type LiveRuns interface {
	LiveOfOwner(ctx context.Context) ([]*model.Run, error)
}
