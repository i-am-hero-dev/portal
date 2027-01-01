// Package service provides project business logic.
package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"
	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ project.Service = (*ProjectService)(nil)

// Config holds service dependencies.
type Config struct {
	Storage        project.Storage
	TaskStorage    task.Storage // optional; without it a workflow change checks no statuses and Delete leaves the tasks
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
	onDelete       []project.DeleteHook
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
	if utf8.RuneCountInString(name) > 100 {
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

	if err := s.createWithFreeKey(ctx, p); err != nil {
		return nil, err
	}

	s.publishEvent(ctx, "project.created", tenantID, p)
	return p, nil
}

// createWithFreeKey stores the project under the first key made from its name
// that no project of the tenant has or had (HERO, HERO2, HERO3 ...). A deleted
// project keeps its key: its tasks still have it, and an old link must not
// open another task.
func (s *ProjectService) createWithFreeKey(ctx context.Context, p *model.Project) error {
	candidates := model.KeyCandidates(p.Key)
	for tried := ""; ; tried = p.Key {
		used, err := s.storage.UsedKeys(ctx, candidates)
		if err != nil {
			return fmt.Errorf("create project: %w", err)
		}
		i := slices.IndexFunc(candidates, func(key string) bool { return !used[key] })
		if i < 0 {
			return errx.Conflict("could not generate unique project key, try a different name")
		}
		p.Key = candidates[i]
		err = s.storage.Create(ctx, p)
		var domainErr *errx.Error
		// A conflict on a key that is still free is about the name. Otherwise
		// another request took the key just now: look for the next one.
		if errors.As(err, &domainErr) && domainErr.Kind() == errx.KindConflict && p.Key != tried {
			continue
		}
		if err != nil {
			return fmt.Errorf("create project: %w", err)
		}
		return nil
	}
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

func (s *ProjectService) publishEvent(ctx context.Context, eventType, tenantID string, data any) {
	evt, err := eventmodel.NewEvent(eventType, tenantID, "project-service", data)
	if err != nil {
		logctx.L(ctx, s.log).Error("create event", zap.Error(err), zap.String("type", eventType))
		return
	}
	if err := s.publisher.Publish(ctx, evt); err != nil {
		logctx.L(ctx, s.log).Error("publish event", zap.Error(err), zap.String("type", eventType))
	}
}
