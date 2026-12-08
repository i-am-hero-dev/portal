// Package service — stale_detection.go defines the StaleDetectionServiceImpl
// type and its constructor. The detection logic lives in stale_detect.go and
// the snooze/clear/count operations live in stale_ops.go.
package service

import (
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/agent/model"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
)

var _ agent.StaleDetectionService = (*StaleDetectionServiceImpl)(nil)

// recentActivityGrace is the duration within which recently updated tasks are
// skipped during detection to avoid race conditions with concurrent user activity.
const recentActivityGrace = 5 * time.Minute

// StaleDetectionServiceImpl detects stale tasks across projects.
type StaleDetectionServiceImpl struct {
	thresholds     model.StaleThresholds
	taskStorage    task.Storage
	projectStorage project.Storage
	actionSvc      agent.Service
	publisher      event.Publisher
	log            *zap.Logger
}

// StaleDetectionConfig holds dependencies for StaleDetectionServiceImpl.
type StaleDetectionConfig struct {
	Thresholds     model.StaleThresholds
	TaskStorage    task.Storage
	ProjectStorage project.Storage
	ActionService  agent.Service
	Publisher      event.Publisher
	Logger         *zap.Logger
}

// NewStaleDetectionService creates a new StaleDetectionServiceImpl.
func NewStaleDetectionService(cfg StaleDetectionConfig) *StaleDetectionServiceImpl {
	th := cfg.Thresholds
	if th == (model.StaleThresholds{}) {
		th = model.DefaultStaleThresholds()
	}
	return &StaleDetectionServiceImpl{
		thresholds:     th,
		taskStorage:    cfg.TaskStorage,
		projectStorage: cfg.ProjectStorage,
		actionSvc:      cfg.ActionService,
		publisher:      cfg.Publisher,
		log:            cfg.Logger,
	}
}
