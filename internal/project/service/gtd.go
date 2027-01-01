// Package service — gtd.go validates and applies the GTD project fields
// and implements MarkReviewed for the weekly review.
package service

import (
	"context"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// applyGTDUpdate validates and applies type/status/area/review interval.
func applyGTDUpdate(ctx context.Context, p *model.Project, in *project.UpdateInput) error {
	if in.Type != nil {
		if !model.IsValidType(*in.Type) {
			return errx.Validation("invalid project type: must be parallel, sequential or single_action")
		}
		p.Type = *in.Type
	}
	if in.Status != nil {
		if !model.IsValidStatus(*in.Status) {
			return errx.Validation("invalid project status: must be active, on_hold, dropped or done")
		}
		p.Status = *in.Status
	}
	if in.Area != nil {
		area := strings.TrimSpace(*in.Area)
		if utf8.RuneCountInString(area) > 60 {
			return errx.Validation("area must be 60 characters or less")
		}
		if !areascope.AllowsArea(ctx, area) {
			return errx.Forbidden("this token may only use areas: " + strings.Join(areascope.From(ctx).Areas, ", "))
		}
		p.Area = area
	}
	if in.ReviewEveryDays != nil {
		if *in.ReviewEveryDays < 1 || *in.ReviewEveryDays > 365 {
			return errx.Validation("review interval must be between 1 and 365 days")
		}
		p.ReviewEveryDays = *in.ReviewEveryDays
	}
	return nil
}

// MarkReviewed stamps LastReviewedAt with the current time.
func (s *ProjectService) MarkReviewed(ctx context.Context, projectID string) (*model.Project, error) {
	oid, err := bson.ObjectIDFromHex(projectID)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	p, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	now := utc.Now()
	before := *p
	p.LastReviewedAt = &now
	if err := s.storage.Update(ctx, &before, p); err != nil {
		return nil, fmt.Errorf("mark project reviewed: %w", err)
	}
	s.publishEvent(ctx, "project.reviewed", tenant.MustGet(ctx), p)
	return p, nil
}
