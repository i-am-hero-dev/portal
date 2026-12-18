// Package service turns GitHub App events into delivery records (HERO-99).
// A repo is matched to projects by their git_remote rules (HERO-90), task
// keys are read from branch names, commit messages and PR titles.
package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/event"
	evmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/live"
	taskdomain "iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// RepoRoutes finds the projects (of any tenant) that list a repo.
type RepoRoutes interface {
	RoutesByRemote(ctx context.Context, remote string) ([]eventmodel.Route, error)
}

// Installations says which tenants own a GitHub App installation (HERO-116).
type Installations interface {
	Tenants(ctx context.Context, installationID int64) ([]string, error)
}

// Tasks finds a task by key in the tenant of ctx.
type Tasks interface {
	FindByKey(ctx context.Context, key string) (*taskmodel.Task, error)
}

// Config holds the dependencies.
type Config struct {
	Storage  delivery.Storage
	Routes   RepoRoutes
	Tasks    Tasks
	Installs Installations
	Inbox    Inbox // optional: new issues go to the inbox (HERO-96)
	// CI is optional: check runs become @ci scenario results (HERO-144).
	CI delivery.CIRecorder
	// CIApps are the GitHub App ids whose check runs count as @ci evidence
	// (HERO-263); empty means GitHub Actions only.
	CIApps []int64
	// Publisher is optional: when set, a saved record is announced on the
	// live stream so an open task page refreshes its Delivery line.
	Publisher event.Publisher
	Logger    *zap.Logger
	Clock     func() time.Time // nil means utc.Now
}

// Validate checks that every dependency is set.
func (c *Config) Validate() error {
	switch {
	case c.Storage == nil:
		return errors.New("delivery: storage is required")
	case c.Routes == nil:
		return errors.New("delivery: routes are required")
	case c.Tasks == nil:
		return errors.New("delivery: tasks are required")
	case c.Installs == nil:
		return errors.New("delivery: installations are required")
	case c.Logger == nil:
		return errors.New("delivery: logger is required")
	}
	return nil
}

// Service records deliveries.
type Service struct {
	cfg Config
	now func() time.Time
	// autoMerge is optional: a completed check run on an agent PR's head
	// starts the auto-merge flow (HERO-171). It is set by SetAutoMerge, not
	// by Config, because the project setting lives in the runner domain,
	// which is wired after this service.
	autoMerge delivery.AutoMergeTrigger
}

// New validates cfg and creates the service.
func New(cfg Config) (*Service, error) { //nolint:gocritic // a config is passed by value everywhere in this repo; CIApps (HERO-263) tipped it over the size limit
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	now := cfg.Clock
	if now == nil {
		now = utc.Now
	}
	return &Service{cfg: cfg, now: now}, nil
}

// SetAutoMerge enables the auto-merge trigger (HERO-171). Call it at
// startup, before the webhook serves.
func (s *Service) SetAutoMerge(t delivery.AutoMergeTrigger) { s.autoMerge = t }

// Get returns the task's record (ErrNotFound when nothing was seen yet).
func (s *Service) Get(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error) {
	return s.cfg.Storage.Find(ctx, taskID)
}

// target is one project that lists the repo, in its tenant's context.
type target struct {
	ctx   context.Context
	route *eventmodel.Route
}

// targets resolves "owner/name" to the projects that list the repo, kept
// only for tenants bound to the installation that sent the event: a
// git_remote rule alone is not proof of owning the repo (HERO-116).
func (s *Service) targets(ctx context.Context, installation int64, repo string) ([]target, error) {
	owners, err := s.cfg.Installs.Tenants(ctx, installation)
	if err != nil {
		return nil, fmt.Errorf("installation tenants: %w", err)
	}
	if len(owners) == 0 {
		s.cfg.Logger.Info("delivery: installation not bound to a tenant, event skipped",
			zap.Int64("installation", installation), zap.String("repo", repo))
		return nil, nil
	}
	routes, err := s.cfg.Routes.RoutesByRemote(ctx, eventmodel.NormalizeRemote("https://github.com/"+repo))
	if err != nil {
		return nil, err
	}
	out := make([]target, 0, len(routes))
	for i := range routes {
		if slices.Contains(owners, routes[i].TenantID) {
			out = append(out, target{ctx: tenant.Set(ctx, routes[i].TenantID), route: &routes[i]})
		}
	}
	return out, nil
}

// update loads (or starts) the record of the project's task key, applies
// fn and saves it. A key with no such task (typo, other project) is skipped;
// any other lookup error is returned, so the webhook answers 500 and GitHub
// redelivers the event instead of it being lost.
func (s *Service) update(t *target, key string, fn func(*model.Delivery)) error {
	task, err := s.cfg.Tasks.FindByKey(t.ctx, key)
	if errors.Is(err, taskdomain.ErrTaskNotFound) {
		s.cfg.Logger.Debug("delivery: task key not found", zap.String("key", key))
		return nil
	}
	if err != nil {
		return fmt.Errorf("find task %s: %w", key, err)
	}
	if task.ProjectID != t.route.ProjectID {
		return nil // the key belongs to another project of the tenant
	}
	d, err := s.cfg.Storage.Find(t.ctx, task.ID)
	if errors.Is(err, delivery.ErrNotFound) {
		d, err = &model.Delivery{TaskID: task.ID, TaskKey: task.Key, ProjectID: task.ProjectID}, nil
	}
	if err != nil {
		return err
	}
	fn(d)
	d.UpdatedAt = s.now()
	if err = s.cfg.Storage.Save(t.ctx, d); err != nil {
		return fmt.Errorf("save delivery of %s: %w", key, err)
	}
	s.announce(t.ctx, d)
	return nil
}

// announce tells the live stream that the record of d's task changed. A
// failed publish is only logged: the record is saved, and a page that missed
// the push catches up on its next refresh.
func (s *Service) announce(ctx context.Context, d *model.Delivery) {
	if s.cfg.Publisher == nil {
		return
	}
	tenantID := tenant.Get(ctx)
	evt, err := evmodel.NewEvent(live.DeliveryChangedTopic, tenantID, "delivery-service", map[string]string{"taskID": d.TaskID.Hex()})
	if err == nil {
		err = s.cfg.Publisher.Publish(ctx, evt)
	}
	if err != nil {
		s.cfg.Logger.Warn("delivery: could not announce a change", zap.String("task", d.TaskKey), zap.Error(err))
	}
}

// branchName strips refs/heads/; tags and other refs give "".
func branchName(ref string) string {
	if b, ok := strings.CutPrefix(ref, "refs/heads/"); ok {
		return b
	}
	return ""
}

// firstLine is a commit title.
func firstLine(msg string) string {
	title, _, _ := strings.Cut(msg, "\n")
	return strings.TrimSpace(title)
}

// ByTasks returns the records of the given tasks keyed by task ID, with one
// storage query. Tasks without a record are absent from the map. The caller
// has already loaded the tasks through the scoped task service; records are
// tenant-scoped by the storage.
func (s *Service) ByTasks(ctx context.Context, taskIDs []bson.ObjectID) (map[bson.ObjectID]*model.Delivery, error) {
	recs, err := s.cfg.Storage.ByTasks(ctx, taskIDs)
	if err != nil {
		return nil, fmt.Errorf("deliveries by tasks: %w", err)
	}
	out := make(map[bson.ObjectID]*model.Delivery, len(recs))
	for i := range recs {
		out[recs[i].TaskID] = &recs[i]
	}
	return out, nil
}
