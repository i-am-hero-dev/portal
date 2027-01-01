package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
)

// updateTries is how often an update without UpdateInput.From reads the project
// again when somebody wrote the same field in between.
const updateTries = 3

// Update changes the fields given in input.
func (s *ProjectService) Update(ctx context.Context, id string, input *project.UpdateInput) (*model.Project, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	if input.Area != nil {
		// Reuse the spelling an existing project already has (own copy: the
		// caller's input is not rewritten).
		spelled, areaErr := s.spellArea(ctx, *input.Area, "")
		if areaErr != nil {
			return nil, areaErr
		}
		cp := *input
		cp.Area = &spelled
		input = &cp
	}

	p, err := s.tryUpdate(ctx, oid, input)
	for i := 1; i < updateTries && input.From == nil && errors.Is(err, project.ErrProjectChanged); i++ {
		p, err = s.tryUpdate(ctx, oid, input)
	}
	if err != nil {
		return nil, err
	}
	s.publishEvent(ctx, "project.updated", tenant.MustGet(ctx), p)
	return p, nil
}

func (s *ProjectService) tryUpdate(ctx context.Context, id bson.ObjectID, input *project.UpdateInput) (*model.Project, error) {
	before := input.From
	if before == nil {
		var err error
		if before, err = s.storage.FindByID(ctx, id); err != nil {
			return nil, fmt.Errorf("find project for update: %w", err)
		}
	}
	after := *before
	if err := applyUpdate(ctx, &after, input); err != nil {
		return nil, err
	}
	if err := s.storage.Update(ctx, before, &after); err != nil {
		return nil, fmt.Errorf("update project: %w", err)
	}
	return &after, nil
}

// applyUpdate validates the input and puts it on p.
func applyUpdate(ctx context.Context, p *model.Project, input *project.UpdateInput) error {
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return project.ErrProjectNameRequired
		}
		if utf8.RuneCountInString(name) > 100 {
			return project.ErrProjectNameTooLong
		}
		p.Name = name
	}
	if input.Description != nil {
		p.Description = strings.TrimSpace(*input.Description)
	}
	applyOverview(p, input.Overview)
	return applyGTDUpdate(ctx, p, input)
}
