package service

import (
	"context"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/errx"
)

// TakeRemove hands the runner its queued folder removals (HERO-178).
func (s *Service) TakeRemove(ctx context.Context, r *model.Runner) ([]model.RemoveRequest, error) {
	return s.cfg.Storage.TakeRemove(ctx, r.ID)
}

// RequestRemove queues the removal of a folder the runner reported; a
// path it did not report is refused here (the runner checks again).
func (s *Service) RequestRemove(ctx context.Context, runnerID, path string, discard bool) error {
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
		for _, f := range r.Status.Folders {
			if f.Path == path {
				var last time.Time
				if res := r.Status.LastRemoval(path); res != nil {
					last = res.At
				}
				if err := s.cfg.Storage.RequestRemove(ctx, id, model.RemoveRequest{Path: path, Discard: discard}, last); err != nil {
					return err
				}
				s.noteChange(r.TenantID)
				return nil
			}
		}
		return errx.Validation("that folder is not one the runner reported")
	}
	return errx.NotFound("runner not found")
}

// endRemove forgets the removals that the report of the runner settles.
func (s *Service) endRemove(ctx context.Context, r *model.Runner, st *model.Status) error {
	var answered []model.RemoveAsk
	for _, a := range r.RemoveAsked {
		if a.Answered(st) {
			answered = append(answered, a)
		}
	}
	if len(answered) == 0 {
		return nil
	}
	return s.cfg.Storage.EndRemove(ctx, r.ID, answered)
}
