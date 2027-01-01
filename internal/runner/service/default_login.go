package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// finishDefault takes the runner's answer to the waiting default-login
// request from its hello. The request stays on the runner until the answer
// arrives, so a change that failed or was interrupted is never dropped
// silently: the runner is asked again, and the page keeps showing it as
// waiting. An answer for a profile nobody asked for is ignored. r is updated
// in place, so the hello reply no longer carries a finished request.
func (s *Service) finishDefault(ctx context.Context, r *model.Runner, d *model.DefaultChange) error {
	if d == nil || d.Profile == "" || d.Profile != r.SetDefault {
		return nil
	}
	d.Clean()
	d.At = s.timeFn()
	done, err := s.cfg.Storage.FinishDefault(ctx, r.ID, *d)
	if err != nil {
		return err
	}
	if done {
		r.SetDefault, r.DefaultResult = "", d
	}
	return nil
}

// RequestDefault asks a runner to make one of its reported profiles its
// default login. Only a profile the runner reported, whose folder exists, can
// be asked for: the runner would refuse anything else.
func (s *Service) RequestDefault(ctx context.Context, runnerID, profile string) error {
	id, err := bson.ObjectIDFromHex(runnerID)
	if err != nil {
		return errx.NotFound("runner not found")
	}
	rs, err := s.cfg.Storage.FindByTenant(ctx)
	if err != nil {
		return err
	}
	for _, r := range rs {
		if r.ID != id || r.RevokedAt != nil {
			continue
		}
		if p := r.Status.ProfileNamed(profile); p == nil || !p.Exists {
			return errx.Validation("that is not a Claude profile this runner reported")
		}
		if err := s.cfg.Storage.RequestDefault(ctx, id, profile); err != nil {
			return err
		}
		s.noteChange(r.TenantID)
		return nil
	}
	return errx.NotFound("runner not found")
}
