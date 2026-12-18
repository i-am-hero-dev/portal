// Package service — plan_review_service_config.go defines the Config struct,
// Validate method, and New constructor for PlanReviewService.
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

// PlanReviewConfig holds all required dependencies for PlanReviewServiceImpl.
type PlanReviewConfig struct {
	PlanStorage    agent.PlanStorage
	RunStorage     agent.PlanningRunStorage
	TaskService    task.Service
	TemporalClient client.Client // for sending approval/rejection signals
	Publisher      event.Publisher
	Logger         *zap.Logger
}

// Validate checks that all required dependencies are present.
func (c PlanReviewConfig) Validate() error {
	var errs []string
	if c.PlanStorage == nil {
		errs = append(errs, "PlanStorage is required")
	}
	if c.RunStorage == nil {
		errs = append(errs, "RunStorage is required")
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
		return fmt.Errorf("plan review service config: %s", strings.Join(errs, ", "))
	}
	return nil
}

// NewPlanReviewService creates a PlanReviewServiceImpl after validating config.
func NewPlanReviewService(cfg PlanReviewConfig) (*PlanReviewServiceImpl, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &PlanReviewServiceImpl{
		planStorage:    cfg.PlanStorage,
		runStorage:     cfg.RunStorage,
		taskSvc:        cfg.TaskService,
		temporalClient: cfg.TemporalClient,
		publisher:      cfg.Publisher,
		log:            cfg.Logger.Named("plan-review-service"),
	}, nil
}
