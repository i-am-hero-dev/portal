package service

import (
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/audit"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
)

// Config holds service dependencies for task operations.
type Config struct {
	Storage        task.Storage
	ProjectStorage project.Storage
	Publisher      event.Publisher
	AuditService   audit.Service
	Logger         *zap.Logger
	// DescriptionHistory is optional; when nil, description edits are not recorded.
	DescriptionHistory task.DescriptionHistoryStorage
	// Watcher is told about status changes, released claims and new links
	// (agent inbox, HERO-91). Optional.
	Watcher task.Watcher
	// EpicGate keeps an epic with blocking QA findings from being done. Every program that
	// closes tasks sets it.
	EpicGate EpicGate
}

// Validate checks that all required dependencies are set.
func (c Config) Validate() error {
	var errs []string
	if c.Storage == nil {
		errs = append(errs, "Storage is required")
	}
	if c.ProjectStorage == nil {
		errs = append(errs, "ProjectStorage is required")
	}
	if c.Publisher == nil {
		errs = append(errs, "Publisher is required")
	}
	if c.AuditService == nil {
		errs = append(errs, "AuditService is required")
	}
	if c.Logger == nil {
		errs = append(errs, "Logger is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("task service config: %s", strings.Join(errs, ", "))
	}
	return nil
}

// New creates a new TaskService with validated dependencies.
func New(cfg Config) (*TaskService, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &TaskService{
		storage:        cfg.Storage,
		projectStorage: cfg.ProjectStorage,
		publisher:      cfg.Publisher,
		auditSvc:       cfg.AuditService,
		log:            cfg.Logger,
		descHistory:    cfg.DescriptionHistory,
		watcher:        cfg.Watcher,
		epicGate:       cfg.EpicGate,
	}, nil
}
