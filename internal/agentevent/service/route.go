package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

var _ agentevent.Routes = (*RouteService)(nil)

// RouteConfig holds the dependencies of RouteService.
type RouteConfig struct {
	Storage agentevent.RouteStorage
	// Sessions reads and attaches a project's sessions (HERO-80).
	Sessions agentevent.ProjectSessionStorage
	Projects agentevent.ProjectResolver
	// Tasks resolves task keys found in branch names while back-filling.
	Tasks agentevent.TaskResolver
	// Logger is required.
	Logger *zap.Logger
	// Clock is the time source; nil means utc.Now.
	Clock func() time.Time
}

// Validate checks that every dependency is set.
func (c *RouteConfig) Validate() error {
	switch {
	case c.Storage == nil:
		return errors.New("agentevent routes: storage is required")
	case c.Sessions == nil:
		return errors.New("agentevent routes: session storage is required")
	case c.Projects == nil:
		return errors.New("agentevent routes: project resolver is required")
	case c.Tasks == nil:
		return errors.New("agentevent routes: task resolver is required")
	case c.Logger == nil:
		return errors.New("agentevent routes: logger is required")
	}
	return nil
}

// RouteService manages routing rules and back-fills past events.
type RouteService struct {
	cfg   RouteConfig
	nowFn func() time.Time
	// repoChanged is optional, see OnRepoChange.
	repoChanged func(ctx context.Context, projectID bson.ObjectID)
	// rulesChanged is optional, see OnRulesChange.
	rulesChanged func(ctx context.Context, projectID bson.ObjectID)
	// repoLeaves is optional, see OnRepoLeaves.
	repoLeaves func(ctx context.Context, projectID bson.ObjectID, remote string) error
}

// OnRepoChange sets what runs after a project got or lost a confirmed repo. A
// pending one changes nothing yet.
func (s *RouteService) OnRepoChange(f func(ctx context.Context, projectID bson.ObjectID)) {
	s.repoChanged = f
}

func (s *RouteService) noteRepoChange(ctx context.Context, projectID bson.ObjectID) {
	if s.repoChanged != nil {
		s.repoChanged(ctx, projectID)
	}
}

// OnRulesChange sets what runs after any rule of a project was proposed, added,
// confirmed or removed: open pages show the list.
func (s *RouteService) OnRulesChange(f func(ctx context.Context, projectID bson.ObjectID)) {
	s.rulesChanged = f
}

func (s *RouteService) noteRulesChange(ctx context.Context, projectID bson.ObjectID) {
	if s.rulesChanged != nil {
		s.rulesChanged(ctx, projectID)
	}
}

// NewRouteService validates cfg and creates the service.
func NewRouteService(cfg RouteConfig) (*RouteService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	now := cfg.Clock
	if now == nil {
		now = utc.Now
	}
	return &RouteService{cfg: cfg, nowFn: now}, nil
}

// project loads a live project through the project service (tenant and area
// scope apply).
func (s *RouteService) project(ctx context.Context, id string) (*projectmodel.Project, error) {
	p, err := s.cfg.Projects.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if p.DeletedAt != nil {
		return nil, errx.NotFound("project not found")
	}
	return p, nil
}

// AddRoute stores the rule and back-fills the last 30 days. The rule is kept
// even when the back-fill fails (the error is returned), because later
// events are routed by it regardless.
func (s *RouteService) AddRoute(ctx context.Context, projectID, kind, pattern string) (*model.Route, int, error) {
	return s.add(ctx, projectID, kind, pattern, "")
}

func (s *RouteService) add(ctx context.Context, projectID, kind, pattern, label string) (*model.Route, int, error) {
	return s.insertRoute(ctx, projectID, kind, pattern, label, "")
}

// insertRoute is the one insert path. A non-empty proposedBy stores the rule as
// pending (HERO-271) and skips the back-fill: a pending repo links nothing.
func (s *RouteService) insertRoute(ctx context.Context, projectID, kind, pattern, label, proposedBy string) (*model.Route, int, error) {
	p, err := s.project(ctx, projectID)
	if err != nil {
		return nil, 0, err
	}
	pid, key := p.ID, p.Key
	r, err := model.NewRoute(kind, pattern)
	if err != nil {
		return nil, 0, err
	}
	if r.Label, err = model.RouteLabel(label); err != nil {
		return nil, 0, err
	}
	// The id is set here (the driver would not write it back) because the
	// back-fill tells "events of this rule" by it.
	r.ID, r.ProjectID, r.ProjectKey, r.Area, r.CreatedAt = bson.NewObjectID(), pid, key, p.Area, s.nowFn()
	if proposedBy != "" {
		r.Status, r.ProposedBy, r.ProposedAt = model.RouteStatusPending, proposedBy, r.CreatedAt
	}
	if err = s.cfg.Storage.InsertRoute(ctx, r); err != nil {
		return nil, 0, err
	}
	// After the back-fill: the panel counts the linked events.
	defer s.noteRulesChange(ctx, pid)
	if r.IsPending() {
		logctx.L(ctx, s.cfg.Logger).Info("agent route proposed", zap.String("project", key), zap.String("by", proposedBy))
		return r, 0, nil
	}
	if r.Kind == model.RouteGitRemote {
		s.noteRepoChange(ctx, pid)
	}
	n, err := s.backfill(ctx, r)
	if err != nil {
		return r, 0, fmt.Errorf("rule saved, back-fill failed: %w", err)
	}
	logctx.L(ctx, s.cfg.Logger).Info("agent route added", zap.String("project", key),
		zap.String("kind", r.Kind), zap.Int("backfilled", n))
	return r, n, nil
}

// ListRoutes returns the project's rules and the number of events assigned to it.
func (s *RouteService) ListRoutes(ctx context.Context, projectID string) (*agentevent.RouteList, error) {
	p, err := s.project(ctx, projectID)
	if err != nil {
		return nil, err
	}
	pid := p.ID
	all, err := s.cfg.Storage.ListRoutes(ctx)
	if err != nil {
		return nil, err
	}
	out := &agentevent.RouteList{}
	for i := range all {
		if all[i].ProjectID == pid {
			out.Routes = append(out.Routes, all[i])
		}
	}
	if out.Events, err = s.cfg.Storage.CountProjectEvents(ctx, pid); err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteRoute removes a rule of the project; events it already caught stay.
func (s *RouteService) DeleteRoute(ctx context.Context, projectID, routeID string) error {
	p, err := s.project(ctx, projectID)
	if err != nil {
		return err
	}
	pid := p.ID
	rid, err := bson.ObjectIDFromHex(routeID)
	if err != nil {
		return errx.Validation("invalid rule id")
	}
	list, err := s.cfg.Storage.ListRoutes(ctx)
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].ID == rid && list[i].ProjectID == pid {
			return s.removeRule(ctx, &list[i])
		}
	}
	return agentevent.ErrRouteNotFound
}

// OnRepoLeaves sets what runs before a repo is removed from a project. Its
// error keeps the repo: what it takes back must not outlive the repo there.
func (s *RouteService) OnRepoLeaves(f func(ctx context.Context, projectID bson.ObjectID, remote string) error) {
	s.repoLeaves = f
}

// removeRule deletes one rule of a project, a repo or a folder.
func (s *RouteService) removeRule(ctx context.Context, r *model.Route) error {
	repo := r.Kind == model.RouteGitRemote
	if repo && s.repoLeaves != nil {
		if err := s.repoLeaves(ctx, r.ProjectID, r.Pattern); err != nil {
			return fmt.Errorf("repo leaves the project: %w", err)
		}
	}
	if err := s.cfg.Storage.DeleteRoute(ctx, r.ProjectID, r.ID); err != nil {
		return err
	}
	s.noteRulesChange(ctx, r.ProjectID)
	if repo {
		s.noteRepoChange(ctx, r.ProjectID)
	}
	return nil
}

// OnProjectDeleted frees the repos and folders of a deleted project, so another
// project can have them and nothing more is matched to the deleted one.
func (s *RouteService) OnProjectDeleted(ctx context.Context, projectID bson.ObjectID) error {
	n, err := s.cfg.Storage.DeleteProjectRoutes(ctx, projectID)
	if err != nil {
		return err
	}
	logctx.L(ctx, s.cfg.Logger).Info("agent routes of a deleted project removed", zap.String("project_id", projectID.Hex()), zap.Int64("rules", n))
	return nil
}
