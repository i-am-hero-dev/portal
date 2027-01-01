// Package service implements the WAL: validation and the "project is
// visible to the caller" rule on top of the storage.
package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/event"

	"iamhero.dev/internal/wal"
	"iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

var _ wal.Service = (*Service)(nil)

// Config holds the dependencies of Service.
type Config struct {
	Storage  wal.Storage
	Projects wal.ProjectChecker
	// Publisher announces a stored entry to the live stream, so an open WAL
	// page shows it at once; nil means no announcement (the page then
	// catches up on its next refresh).
	Publisher event.Publisher
	// Logger is for announce failures; nil means no logging.
	Logger *zap.Logger
	// Clock is the time source; nil means utc.Now.
	Clock func() time.Time
}

// Service is the WAL.
type Service struct {
	cfg Config
}

// New creates the service.
func New(cfg Config) (*Service, error) {
	if cfg.Storage == nil || cfg.Projects == nil {
		return nil, errors.New("wal: storage and projects are required")
	}
	if cfg.Logger == nil {
		cfg.Logger = zap.NewNop()
	}
	if cfg.Clock == nil {
		cfg.Clock = utc.Now
	}
	return &Service{cfg: cfg}, nil
}

// projectKey checks the key's shape and that the project is visible.
func (s *Service) projectKey(ctx context.Context, key string) (string, error) {
	key = strings.ToUpper(strings.TrimSpace(key))
	if !taskkey.ValidProject(key) {
		return "", errx.Validation("project_key must be a project key such as HERO")
	}
	if err := s.cfg.Projects.Check(ctx, key); err != nil {
		return "", err
	}
	return key, nil
}

// Append validates everything first, then checks the project, then writes.
// The time is the server's: a caller cannot back-date an entry. With a Key that
// is stored already it returns that entry and neither writes nor announces.
func (s *Service) Append(ctx context.Context, in *wal.AppendInput) (*model.Entry, error) {
	e := &model.Entry{ID: bson.NewObjectID(), TenantID: tenant.Get(ctx), Author: strings.TrimSpace(in.Author), ImportKey: in.Key}
	var err error
	if e.Kind, err = model.ParseKind(in.Kind); err != nil {
		return nil, err
	}
	if e.Title, err = model.CleanTitle(in.Title); err != nil {
		return nil, err
	}
	if e.Body, err = model.CleanBody(in.Body); err != nil {
		return nil, err
	}
	if e.TaskKeys, err = model.CleanTaskKeys(in.TaskKeys); err != nil {
		return nil, err
	}
	if e.Commits, err = model.CleanCommits(in.Commits); err != nil {
		return nil, err
	}
	if e.Session, err = model.CleanSession(in.Session); err != nil {
		return nil, err
	}
	if e.ProjectKey, err = s.projectKey(ctx, in.ProjectKey); err != nil {
		return nil, err
	}
	e.CreatedAt = s.cfg.Clock()
	if e.ImportKey != "" { // as it is stored, so that every caller gets the same entry
		e.CreatedAt = e.CreatedAt.Truncate(time.Millisecond)
	}
	inserted, err := s.cfg.Storage.Insert(ctx, e)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return s.cfg.Storage.ByKey(ctx, e.ProjectKey, e.ImportKey)
	}
	s.announce(ctx, e)
	return e, nil
}

// Read returns the newest entries first. A Before id that names no entry of
// the project is a validation error, not an empty page.
func (s *Service) Read(ctx context.Context, in *wal.ReadInput) ([]model.Entry, error) {
	key, err := s.projectKey(ctx, in.ProjectKey)
	if err != nil {
		return nil, err
	}
	f := &wal.Filter{ProjectKey: key, Since: in.Since, Limit: clampLimit(in.Limit)}
	if in.Kind != "" {
		if f.Kind, err = model.ParseKind(in.Kind); err != nil {
			return nil, err
		}
	}
	if in.TaskKey != "" {
		tk := strings.ToUpper(strings.TrimSpace(in.TaskKey))
		if !taskkey.Valid(tk) {
			return nil, errx.Validation("task_key must be a task key such as HERO-12")
		}
		f.TaskKey = tk
	}
	if f.Session, err = model.CleanSession(in.Session); err != nil {
		return nil, err
	}
	f.Query = strings.TrimSpace(in.Query)
	if len([]rune(f.Query)) > 200 {
		return nil, errx.Validation("query is longer than 200 characters")
	}
	if in.Before != "" {
		id, err := bson.ObjectIDFromHex(in.Before)
		if err != nil {
			return nil, errx.Validation("before is not an entry id")
		}
		at, err := s.cfg.Storage.Get(ctx, key, id)
		if err != nil {
			return nil, err
		}
		f.BeforeID, f.BeforeAt = at.ID, at.CreatedAt
	}
	return s.cfg.Storage.Find(ctx, f)
}

func clampLimit(n int) int {
	switch {
	case n <= 0:
		return wal.DefaultLimit
	case n > wal.MaxLimit:
		return wal.MaxLimit
	}
	return n
}
