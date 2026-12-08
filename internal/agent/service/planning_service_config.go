// Package service — planning_service_config.go defines the Config struct,
// Validate method, and New constructor for the PlanningService.
package service

import (
	"fmt"
	"strings"

	"go.temporal.io/sdk/client"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/task"
)

// PlanningConfig holds all required dependencies for PlanningServiceImpl.
type PlanningConfig struct {
	RunStorage     agent.PlanningRunStorage
	TierChecker    agent.TierChecker
	TaskService    task.Service
	TemporalClient client.Client
	Publisher      event.Publisher
	Logger         *zap.Logger
}

// Validate checks that all required dependencies are present.
func (c PlanningConfig) Validate() error {
	var errs []string
	if c.RunStorage == nil {
		errs = append(errs, "RunStorage is required")
	}
	if c.TierChecker == nil {
		errs = append(errs, "TierChecker is required")
	}
	if c.TaskService == nil {
		errs = append(errs, "TaskService is required")
	}
	if c.TemporalClient == nil {
		errs = append(errs, "TemporalClient is required")
	}
	if c.Publisher == nil {
		errs = append(errs, "Publisher is required")
	}
	if c.Logger == nil {
		errs = append(errs, "Logger is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("planning service config: %s", strings.Join(errs, ", "))
	}
	return nil
}

// NewPlanningService creates a new PlanningServiceImpl after validating the config.
func NewPlanningService(cfg PlanningConfig) (*PlanningServiceImpl, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &PlanningServiceImpl{
		runStorage:     cfg.RunStorage,
		tierChecker:    cfg.TierChecker,
		taskSvc:        cfg.TaskService,
		temporalClient: cfg.TemporalClient,
		publisher:      cfg.Publisher,
		log:            cfg.Logger.Named("planning-service"),
	}, nil
}
