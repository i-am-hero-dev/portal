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

// Config holds the dependencies.
type Config struct {
	Sets  tasktier.Sets
	Reads tasktier.Reads
	Repos tasktier.ProjectRepos
	// RepoFiles: the GitHub App is configured, so the waiter reads the repo
	// files. Without it nobody does, and the repo level is skipped.
	RepoFiles bool
	// Tasks writes the tier values of a task; nil = tasks cannot be written
	// (set editors and resolver tests need no task storage).
	Tasks   tasktier.TaskWriter
	Logger  *zap.Logger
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
	sets      tasktier.Sets
	reads     tasktier.Reads
	repos     tasktier.ProjectRepos
	tasks     tasktier.TaskWriter
	log       *zap.Logger
	now       func() time.Time
	repoFiles bool
	changed   func(ctx context.Context, taskID bson.ObjectID)
}

// New builds the service.
func New(cfg Config) (*Service, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	s := &Service{sets: cfg.Sets, reads: cfg.Reads, repos: cfg.Repos, repoFiles: cfg.RepoFiles, tasks: cfg.Tasks, log: cfg.Logger, now: cfg.NowFunc}
	if s.now == nil {
		s.now = utc.Now
	}
	return s, nil
}

// OnChanged has fn told of every tier value that was written; call it before use.
func (s *Service) OnChanged(fn func(ctx context.Context, taskID bson.ObjectID)) { s.changed = fn }

func (s *Service) told(ctx context.Context, taskID bson.ObjectID) {
	if s.changed != nil {
		s.changed(ctx, taskID)
	}
}

// Active returns the one set in force for the project, from the highest
// level that has one: the repo file, else the project's set, else the user's
// (created from the built-in set on first use). A lower level never merges
// with a higher one. Every level that holds a set is listed in Levels with
// its version.
func (s *Service) Active(ctx context.Context, projectID bson.ObjectID) (tasktier.Active, error) {
	memo := tasktier.RenderMemoOf(ctx)
	if a, ok := memo.Active(projectID); ok {
		return a, nil
	}
	a, err := s.resolveActive(ctx, projectID)
	if err == nil {
		memo.SetActive(projectID, &a)
	}
	return a, err
}

// resolveActive is Active without the list render's memo.
func (s *Service) resolveActive(ctx context.Context, projectID bson.ObjectID) (tasktier.Active, error) {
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
	if repoRead.row.Behind() {
		a.Behind, a.PushedAt = true, repoRead.row.PushedAt
	}
	return a, nil
}

// projectRow is the project's row, or an empty one.
func (s *Service) projectRow(ctx context.Context, projectID bson.ObjectID) (*tasktier.ProjectRow, error) {
	memo := tasktier.RenderMemoOf(ctx)
	if row, ok := memo.Row(projectID); ok {
		return rowOrEmpty(row), nil
	}
	row, err := s.sets.Project(ctx, projectID)
	if errors.Is(err, tasktier.ErrNotFound) {
		memo.SetRow(projectID, nil)
		return &tasktier.ProjectRow{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read project tier set: %w", err)
	}
	memo.SetRow(projectID, row)
	return row, nil
}

func rowOrEmpty(row *tasktier.ProjectRow) *tasktier.ProjectRow {
	if row == nil {
		return &tasktier.ProjectRow{}
	}
	return row
}

// ownSet is the user's set. The first read stores a copy of the built-in
// set, and from then on that copy is the user's: editing it never touches
// Builtin(), and a later change to Builtin() reaches no existing user.
func (s *Service) ownSet(ctx context.Context) (tasktier.Set, error) {
	if tenant.Get(ctx) == "" {
		return nil, errors.New("tier sets need a tenant in the context")
	}
	memo := tasktier.RenderMemoOf(ctx)
	if set, ok := memo.User(); ok {
		return set, nil
	}
	row, err := s.sets.User(ctx)
	if errors.Is(err, tasktier.ErrNotFound) {
		row, err = s.sets.CreateUserIfAbsent(ctx, tasktier.Builtin())
	}
	if err != nil {
		return nil, fmt.Errorf("read user tier set: %w", err)
	}
	memo.SetUser(row.Tiers)
	return row.Tiers, nil
}

// UserSet returns the user's set, creating it from the built-in one if needed.
func (s *Service) UserSet(ctx context.Context) (tasktier.Set, error) { return s.ownSet(ctx) }
