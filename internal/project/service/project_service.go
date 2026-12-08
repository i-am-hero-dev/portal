// Package service provides project business logic.
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ project.Service = (*ProjectService)(nil)

// Config holds service dependencies.
type Config struct {
	Storage        project.Storage
	TaskStorage    task.Storage // optional; needed for workflow validation (status-in-use check)
	Logger         *zap.Logger
	Publisher      event.Publisher
	BillingChecker project.BillingChecker
}

// Validate checks that all required dependencies are set.
func (c Config) Validate() error {
	var errs []string
	if c.Storage == nil {
		errs = append(errs, "Storage is required")
	}
	if c.Logger == nil {
		errs = append(errs, "Logger is required")
	}
	if c.Publisher == nil {
		errs = append(errs, "Publisher is required")
	}
	if c.BillingChecker == nil {
		errs = append(errs, "BillingChecker is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("project service config: %s", strings.Join(errs, ", "))
	}
	return nil
}

// ProjectService implements project.Service.
type ProjectService struct {
	storage        project.Storage
	taskStorage    task.Storage
	log            *zap.Logger
	publisher      event.Publisher
	billingChecker project.BillingChecker
	timeFn         func() time.Time
}

// SetTimeFn sets the time function for testing.
func (s *ProjectService) SetTimeFn(timeFn func() time.Time) {
	s.timeFn = timeFn
}

// New creates a new ProjectService.
func New(cfg Config) (*ProjectService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &ProjectService{
		storage:        cfg.Storage,
		taskStorage:    cfg.TaskStorage,
		log:            cfg.Logger,
		publisher:      cfg.Publisher,
		billingChecker: cfg.BillingChecker,
		timeFn:         utc.DefaultTimeFn(),
	}, nil
}

// Create creates a new project.
func (s *ProjectService) Create(ctx context.Context, input *project.CreateInput) (*model.Project, error) {
	if err := s.billingChecker.CheckProjectLimit(ctx); err != nil {
		return nil, err
	}

	name := strings.TrimSpace(input.Name)
	if name == "" {
		return nil, project.ErrProjectNameRequired
	}
	if len(name) > 100 {
		return nil, project.ErrProjectNameTooLong
	}

	spelled, err := s.spellArea(ctx, input.Area, "")
	if err != nil {
		return nil, err
	}
	area, err := scopedArea(ctx, spelled)
	if err != nil {
		return nil, err
	}
	input.Area = area

	tenantID := tenant.MustGet(ctx)

	p := &model.Project{
		TenantID:    tenantID,
		Name:        name,
		Key:         model.GenerateKey(name),
		Description: strings.TrimSpace(input.Description),
		Area:        strings.TrimSpace(input.Area),
		Settings: model.Settings{
			StatusWorkflow: taskmodel.DefaultWorkflow(),
		},
	}

	if err := s.storage.Create(ctx, p); err != nil {
		// If the generated key collides with an existing project in this tenant,
		// retry with numeric suffixes (e.g., HERO -> HERO2 -> HERO3).
		var domainErr *errx.Error
		if !errors.As(err, &domainErr) || domainErr.Kind() != errx.KindConflict {
			return nil, fmt.Errorf("create project: %w", err)
		}
		if retryErr := s.createWithKeySuffix(ctx, p); retryErr != nil {
			return nil, retryErr
		}
	}

	s.publishEvent(ctx, "project.created", tenantID, p)
	return p, nil
}

// createWithKeySuffix retries project creation with numeric key suffixes
// when the base key conflicts with an existing project in the same tenant.
// Tries up to 9 suffixes (e.g., HERO2..HERO10) before giving up.
func (s *ProjectService) createWithKeySuffix(ctx context.Context, p *model.Project) error {
	baseKey := p.Key
	for i := 2; i <= 10; i++ {
		p.Key = fmt.Sprintf("%s%d", baseKey, i)
		if err := s.storage.Create(ctx, p); err != nil {
			var domainErr *errx.Error
			if errors.As(err, &domainErr) && domainErr.Kind() == errx.KindConflict {
				continue
			}
			return fmt.Errorf("create project: %w", err)
		}
		return nil
	}
	return errx.Conflict("could not generate unique project key, try a different name")
}

// GetByID returns a project by ID.
func (s *ProjectService) GetByID(ctx context.Context, id string) (*model.Project, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}
	return s.storage.FindByID(ctx, oid)
}

// List returns all active projects for the current tenant.
func (s *ProjectService) List(ctx context.Context) ([]*model.Project, error) {
	return s.storage.FindByTenant(ctx)
}

// Update updates an existing project.
func (s *ProjectService) Update(ctx context.Context, id string, input *project.UpdateInput) (*model.Project, error) {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return nil, project.ErrProjectNotFound
	}

	p, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, fmt.Errorf("find project for update: %w", err)
	}

	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" {
			return nil, project.ErrProjectNameRequired
		}
		if len(name) > 100 {
			return nil, project.ErrProjectNameTooLong
		}
		p.Name = name
	}
	if input.Description != nil {
		p.Description = strings.TrimSpace(*input.Description)
	}
	applyOverview(p, input.Overview)
	if input.Area != nil {
		// Reuse the spelling an existing project already has (own copy: the
		// caller's input is not rewritten).
		spelled, err := s.spellArea(ctx, *input.Area, "")
		if err != nil {
			return nil, err
		}
		cp := *input
		cp.Area = &spelled
		input = &cp
	}
	if err := applyGTDUpdate(ctx, p, input); err != nil {
		return nil, err
	}

	tenantID := tenant.MustGet(ctx)

	if err := s.storage.Update(ctx, p); err != nil {
		return nil, fmt.Errorf("update project: %w", err)
	}

	s.publishEvent(ctx, "project.updated", tenantID, p)
	return p, nil
}

// Delete soft-deletes a project.
func (s *ProjectService) Delete(ctx context.Context, id string) error {
	oid, err := bson.ObjectIDFromHex(id)
	if err != nil {
		return project.ErrProjectNotFound
	}

	if err := s.storage.SoftDelete(ctx, oid); err != nil {
		return fmt.Errorf("delete project: %w", err)
	}

	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "project.deleted", tenantID, map[string]string{"id": id})
	return nil
}

func (s *ProjectService) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "project-service", data)
	if err != nil {
		s.log.Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		s.log.Error("publish event", zap.Error(err), zap.String("type", eventType))
	}
}
