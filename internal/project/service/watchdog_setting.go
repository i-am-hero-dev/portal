package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/project"
	"iamhero.dev/pkg/errx"
)

// SetStuckAfter stores how many minutes a session holding a task of the
// project may be silent before it is estimated to be stuck. 0 means the
// default; otherwise the value must be inside the allowed bounds, so a typo
// cannot silence the watchdog or make it flag every long build.
func (s *ProjectService) SetStuckAfter(ctx context.Context, projectID string, minutes int) error {
	if minutes != 0 && (minutes < model.MinStuckMinutes || minutes > model.MaxStuckMinutes) {
		return errx.Validation(fmt.Sprintf("Enter a number of minutes from %d to %d, or leave it empty for the default (%d)",
			model.MinStuckMinutes, model.MaxStuckMinutes, int(model.DefaultStuckAfter.Minutes())))
	}
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return project.ErrProjectNotFound
	}
	p, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return fmt.Errorf("find project for stuck limit: %w", err)
	}
	before := *p
	p.Settings.StuckAfterMinutes = minutes
	if err := s.storage.Update(ctx, &before, p); err != nil {
		return fmt.Errorf("update project stuck limit: %w", err)
	}
	return nil
}
