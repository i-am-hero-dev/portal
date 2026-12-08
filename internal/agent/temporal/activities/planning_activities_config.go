// Package activities — planning_activities_config.go defines the Config
// struct and constructor for PlanningActivities.
package activities

import (
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/llm"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
)

// PlanningActivitiesConfig holds all dependencies for planning activities.
type PlanningActivitiesConfig struct {
	TaskService       task.Service
	ProjectService    project.Service   // optional — nil if project service not configured
	CodeSymbolQuerier CodeSymbolQuerier // optional — nil if Neo4j not configured
	LLMClient         llm.Client
	PlanStorage       agent.PlanStorage
	RunStorage        agent.PlanningRunStorage
	Publisher         event.Publisher // optional — for event publishing
	Logger            *zap.Logger
}

// Validate checks that all required dependencies are present.
func (c PlanningActivitiesConfig) Validate() error {
	var errs []string
	if c.TaskService == nil {
		errs = append(errs, "TaskService is required")
	}
	if c.LLMClient == nil {
		errs = append(errs, "LLMClient is required")
	}
	if c.PlanStorage == nil {
		errs = append(errs, "PlanStorage is required")
	}
	if c.RunStorage == nil {
		errs = append(errs, "RunStorage is required")
	}
	if c.Logger == nil {
		errs = append(errs, "Logger is required")
	}
	if len(errs) > 0 {
		return fmt.Errorf("planning activities config: %s", strings.Join(errs, ", "))
	}
	return nil
}
