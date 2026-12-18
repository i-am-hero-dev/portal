// Package service decides which tier set is in force for a project and edits
// the user's and projects' sets.
package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// DefaultTTL is how long a read of the repo file counts as fresh when no push
// told us otherwise.
const DefaultTTL = 10 * time.Minute

// Config holds the dependencies. Files may be nil: a hub without the GitHub
// App then never reads a repo file and the level is simply skipped.
type Config struct {
	Sets  tasktier.Sets
	Reads tasktier.Reads
	Files tasktier.Files
	Repos tasktier.ProjectRepos
	// Tasks writes the tier values of a task; nil = tasks cannot be written
	// (set editors and resolver tests need no task storage).
	Tasks   tasktier.TaskWriter
	Logger  *zap.Logger
	TTL     time.Duration
	NowFunc func() time.Time // tests inject a clock; default utc.Now
}

// Validate checks the required dependencies.
func (c *Config) Validate() error {
	if c.Sets == nil || c.Reads == nil || c.Repos == nil || c.Logger == nil {
		return errors.New("tasktier service: sets, reads, repos and logger are required")
	}
	return nil
}

// Service resolves and edits tier sets.
type Service struct {
	sets  tasktier.Sets
	reads tasktier.Reads
	files tasktier.Files
	repos tasktier.ProjectRepos
	tasks tasktier.TaskWriter
	log   *zap.Logger
	ttl   time.Duration
	now   func() time.Time
}

// New builds the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Service{sets: cfg.Sets, reads: cfg.Reads, files: cfg.Files, repos: cfg.Repos, tasks: cfg.Tasks, log: cfg.Logger, ttl: cfg.TTL, now: cfg.NowFunc}
	if s.ttl <= 0 {
		s.ttl = DefaultTTL
	}
	if s.now == nil {
		s.now = utc.Now
	}
	return s, nil
}

// Active returns the one set in force for the project, from the highest
// level that has one: the repo file, else the project's set, else the user's
// (created from the built-in set on first use). A lower level never merges
// with a higher one. Every level that holds a set is listed in Levels with
// its version.
func (s *Service) Active(ctx context.Context, projectID bson.ObjectID) (tasktier.Active, error) {
	row, err := s.projectRow(ctx, projectID)
	if err != nil {
		return tasktier.Active{}, err
	}
	user, err := s.ownSet(ctx)
	if err != nil {
		return tasktier.Active{}, err
	}
	repoRead, err := s.repoLevel(ctx, projectID)
	if err != nil {
		return tasktier.Active{}, err
	}
	a := tasktier.Active{Gates: row.Gates, Levels: []tasktier.Level{
		{Source: tasktier.SourceRepo, Present: repoRead.present(), Version: repoRead.version()},
		{Source: tasktier.SourceProject, Present: len(row.Tiers) > 0, Version: row.Tiers.Version()},
		{Source: tasktier.SourceUser, Present: true, Version: user.Version()},
	}}
	switch {
	case repoRead.decided():
		repoRead.fill(&a)
	case len(row.Tiers) > 0:
		a.Source, a.Set, a.Version = tasktier.SourceProject, row.Tiers, row.Tiers.Version()
	default:
		a.Source, a.Set, a.Version = tasktier.SourceUser, user, user.Version()
	}
	return a, nil
}

// projectRow is the project's row, or an empty one.
func (s *Service) projectRow(ctx context.Context, projectID bson.ObjectID) (*tasktier.ProjectRow, error) {
	row, err := s.sets.Project(ctx, projectID)
	if errors.Is(err, tasktier.ErrNotFound) {
		return &tasktier.ProjectRow{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read project tier set: %w", err)
	}
	return row, nil
}

// ownSet is the user's set. The first read stores a copy of the built-in
// set, and from then on that copy is the user's: editing it never touches
// Builtin(), and a later change to Builtin() reaches no existing user.
func (s *Service) ownSet(ctx context.Context) (tasktier.Set, error) {
	if tenant.Get(ctx) == "" {
		return nil, errors.New("tier sets need a tenant in the context")
	}
	row, err := s.sets.User(ctx)
	if errors.Is(err, tasktier.ErrNotFound) {
		row, err = s.sets.CreateUserIfAbsent(ctx, tasktier.Builtin())
	}
	if err != nil {
		return nil, fmt.Errorf("read user tier set: %w", err)
	}
	return row.Tiers, nil
}

// UserSet returns the user's set, creating it from the built-in one if needed.
func (s *Service) UserSet(ctx context.Context) (tasktier.Set, error) { return s.ownSet(ctx) }
