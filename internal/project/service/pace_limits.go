package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// SetPaceLimits stores the limits over which the pace card of the project marks a
// week: the share of repairs among the done tasks, in percent, and the number of
// tasks taken back (rolled back or opened again). 0 means the default.
func (s *ProjectService) SetPaceLimits(ctx context.Context, projectID string, repairsPct, takenBack int) error {
	if repairsPct < 0 || repairsPct > model.MaxPaceRepairsPct {
		return errx.Validation(fmt.Sprintf("Repairs: enter a percent from 1 to %d, or leave it empty for the default (%d%%)",
			model.MaxPaceRepairsPct, model.DefaultPaceRepairsPct))
	}
	if takenBack < 0 || takenBack > model.MaxPaceTakenBack {
		return errx.Validation(fmt.Sprintf("Taken back: enter a number from 1 to %d, or leave it empty for the default (%d)",
			model.MaxPaceTakenBack, model.DefaultPaceTakenBack))
	}
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return project.ErrProjectNotFound
	}
	p, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return fmt.Errorf("find project for pace limits: %w", err)
	}
	before := *p
	p.Settings.PaceRepairsPct, p.Settings.PaceTakenBack = repairsPct, takenBack
	if err := s.storage.Update(ctx, &before, p); err != nil {
		return fmt.Errorf("update project pace limits: %w", err)
	}
	return nil
}
