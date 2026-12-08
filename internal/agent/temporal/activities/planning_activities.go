// Package activities — planning_activities.go defines the PlanningActivities
// struct that holds dependencies and registers all planning activities on
// the Temporal worker.
package activities

import (
	"go.temporal.io/sdk/activity"
	"go.temporal.io/sdk/worker"
	"go.uber.org/zap"

	"iamhero.dev/internal/agent"
	"iamhero.dev/internal/event"
	"iamhero.dev/internal/llm"
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/task"
)

// PlanningActivities groups all planning-related Temporal activities.
// Each activity method corresponds to a step in the planning workflow pipeline.
type PlanningActivities struct {
	taskSvc           task.Service
	projSvc           project.Service
	codeSymbolQuerier CodeSymbolQuerier
	llmClient         llm.Client
	planStorage       agent.PlanStorage
	runStorage        agent.PlanningRunStorage
	publisher         event.Publisher
	log               *zap.Logger
}

// NewPlanningActivities creates a new PlanningActivities after validating config.
func NewPlanningActivities(cfg PlanningActivitiesConfig) (*PlanningActivities, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	return &PlanningActivities{
		taskSvc:           cfg.TaskService,
		projSvc:           cfg.ProjectService,
		codeSymbolQuerier: cfg.CodeSymbolQuerier,
		llmClient:         cfg.LLMClient,
		planStorage:       cfg.PlanStorage,
		runStorage:        cfg.RunStorage,
		publisher:         cfg.Publisher,
		log:               cfg.Logger.Named("planning-activities"),
	}, nil
}

// Register registers all planning activities on the Temporal worker.
func (a *PlanningActivities) Register(w worker.Worker) {
	w.RegisterActivityWithOptions(a.gatherPlanningContext, activity.RegisterOptions{
		Name: GatherPlanningContextActivityName,
	})
	w.RegisterActivityWithOptions(a.analyzeWithLLM, activity.RegisterOptions{
		Name: AnalyzeWithLLMActivityName,
	})
	w.RegisterActivityWithOptions(a.generateSubtasks, activity.RegisterOptions{
		Name: GenerateSubtasksActivityName,
	})
	w.RegisterActivityWithOptions(a.updatePlanningStatus, activity.RegisterOptions{
		Name: UpdatePlanningStatusActivityName,
	})
	w.RegisterActivityWithOptions(a.publishFailureEvent, activity.RegisterOptions{
		Name: PublishFailureEventActivityName,
	})
}
