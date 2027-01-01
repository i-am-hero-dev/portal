// Package workflows — planning_workflow.go orchestrates the autonomous planning
// pipeline: gather context → analyze with LLM → store plan → await approval.
// Each step is a separate Temporal activity with independent retry policies.
//
// NOTE: I/O types are mirrored from the activities package to avoid import
// cycles (workflows ↔ activities). Temporal serializes via JSON, so field
// names and types must match between both packages.
package workflows

import (
	"fmt"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/agent/model"
)

// PlanningWorkflowName is the registered name for the planning workflow.
const PlanningWorkflowName = "agent.planning"

// PlanningWorkflowTimeout is the maximum duration for a single planning
// workflow execution. Must exceed the 24h auto-expiry timer for signal wait.
const PlanningWorkflowTimeout = 25 * time.Hour

// PlanningWorkflowInput contains the parameters passed to the planning workflow.
type PlanningWorkflowInput struct {
	TenantID      string `json:"tenantID"`
	ProjectID     string `json:"projectID"`
	TaskID        string `json:"taskID"`
	PlanningRunID string `json:"planningRunID"`
}

// PlanningWorkflowOutput contains the result of a planning workflow execution.
type PlanningWorkflowOutput struct {
	Status       string `json:"status"`
	SubtaskCount int    `json:"subtaskCount"`
	Error        string `json:"error,omitempty"`
}

// PlanningStatusQuery is returned by the Temporal query handler to provide
// live workflow progress to the API without polling MongoDB.
type PlanningStatusQuery struct {
	CurrentStep string `json:"currentStep"`
	Progress    int    `json:"progress"` // 0-100%
	SubtaskCnt  int    `json:"subtaskCount"`
	ErrMessage  string `json:"errorMessage,omitempty"`
}

// Mirrored activity I/O types — must match activities package JSON tags.
type gatherInput struct {
	TenantID  string `json:"tenantID"`
	ProjectID string `json:"projectID"`
	TaskID    string `json:"taskID"`
}

type gatherOutput struct {
	Context          model.PlanningContext `json:"context"`
	GatherDurationMs int64                 `json:"gatherDurationMs"`
}

type llmInput struct {
	TaskID          string                `json:"taskID"`
	TaskTitle       string                `json:"taskTitle"`
	TaskDescription string                `json:"taskDescription"`
	Context         model.PlanningContext `json:"context"`
}

type llmOutput struct {
	ParsedPlan         model.GeneratedPlan `json:"parsedPlan"`
	TokensUsed         int64               `json:"tokensUsed"`
	AnalysisDurationMs int64               `json:"analysisDurationMs"`
}

type storeInput struct {
	TenantID      string              `json:"tenantID"`
	ProjectID     string              `json:"projectID"`
	TaskID        string              `json:"taskID"`
	PlanningRunID string              `json:"planningRunID"`
	Plan          model.GeneratedPlan `json:"plan"`
}

type storeOutput struct {
	SubtaskCount int           `json:"subtaskCount"`
	PlanID       bson.ObjectID `json:"planID"`
}

// PlanningWorkflow orchestrates the autonomous planning pipeline.
type PlanningWorkflow struct{}

// Register registers the planning workflow on a Temporal worker.
func (w *PlanningWorkflow) Register(wr worker.Worker) {
	wr.RegisterWorkflowWithOptions(w.Execute, workflow.RegisterOptions{Name: PlanningWorkflowName})
}

// Execute runs the full planning pipeline with production retry policies,
// status tracking, and signal-based approval. Registers a query handler
// for live status queries from the API.
func (w *PlanningWorkflow) Execute(ctx workflow.Context, input PlanningWorkflowInput) (*PlanningWorkflowOutput, error) {
	logger := workflow.GetLogger(ctx)
	logger.Info("planning workflow started", "taskID", input.TaskID, "planningRunID", input.PlanningRunID)

	// Query handler state — updated before/after each activity.
	queryState := &PlanningStatusQuery{CurrentStep: "initializing", Progress: 0}
	if err := workflow.SetQueryHandler(ctx, "planning_status", func() (*PlanningStatusQuery, error) {
		return queryState, nil
	}); err != nil {
		logger.Error("failed to register query handler", "error", err.Error())
	}

	// Step 0: Update status → analyzing.
	queryState.CurrentStep = "analyzing"
	queryState.Progress = 10
	if err := w.updateStatus(ctx, input, model.PlanningStatusAnalyzing, ""); err != nil {
		return w.failWorkflow(ctx, input, err)
	}

	// Step 1: Gather planning context from KG + task data.
	gCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 30 * time.Second,
		HeartbeatTimeout:    5 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 2 * time.Second, BackoffCoefficient: 2.0,
			MaximumAttempts: 3, MaximumInterval: 15 * time.Second,
		},
	})

	var gOut gatherOutput
	if err := workflow.ExecuteActivity(gCtx, gatherContextActivity,
		gatherInput{TenantID: input.TenantID, ProjectID: input.ProjectID, TaskID: input.TaskID},
	).Get(ctx, &gOut); err != nil {
		queryState.ErrMessage = "Knowledge graph query failed"
		return w.failWorkflow(ctx, input, fmt.Errorf("gather context: %w", err))
	}

	logger.Info("context gathered", "codeSymbols", len(gOut.Context.CodeSymbols), "durationMs", gOut.GatherDurationMs)

	// Step 2: Update status → generating.
	queryState.CurrentStep = "generating"
	queryState.Progress = 30
	if err := w.updateStatus(ctx, input, model.PlanningStatusGenerating, ""); err != nil {
		return w.failWorkflow(ctx, input, err)
	}

	// Step 3: Analyze with LLM — most time-consuming step.
	lCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 90 * time.Second,
		HeartbeatTimeout:    10 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 5 * time.Second, BackoffCoefficient: 2.0,
			MaximumAttempts: 3, MaximumInterval: 30 * time.Second,
		},
	})

	var lOut llmOutput
	if err := workflow.ExecuteActivity(lCtx, analyzeWithLLMActivity,
		llmInput{TaskID: input.TaskID, TaskTitle: gOut.Context.Task.Title, TaskDescription: gOut.Context.Task.Description, Context: gOut.Context},
	).Get(ctx, &lOut); err != nil {
		queryState.ErrMessage = "AI analysis timed out"
		return w.failWorkflow(ctx, input, fmt.Errorf("LLM analysis: %w", err))
	}

	queryState.Progress = 70
	queryState.SubtaskCnt = lOut.ParsedPlan.SubtaskCount
	logger.Info("LLM analysis complete", "subtaskCount", lOut.ParsedPlan.SubtaskCount, "tokensUsed", lOut.TokensUsed)

	// Step 4: Store plan for review.
	sCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 15 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 1 * time.Second, BackoffCoefficient: 2.0, MaximumAttempts: 3,
		},
	})

	var sOut storeOutput
	if err := workflow.ExecuteActivity(sCtx, generateSubtasks,
		storeInput{TenantID: input.TenantID, ProjectID: input.ProjectID, TaskID: input.TaskID, PlanningRunID: input.PlanningRunID, Plan: lOut.ParsedPlan},
	).Get(ctx, &sOut); err != nil {
		queryState.ErrMessage = "Failed to store plan"
		return w.failWorkflow(ctx, input, fmt.Errorf("store plan: %w", err))
	}

	// Step 5: Wait for approval signal.
	queryState.CurrentStep = "awaiting_approval"
	queryState.Progress = 90
	queryState.SubtaskCnt = sOut.SubtaskCount
	logger.Info("plan stored, waiting for approval signal", "subtaskCount", sOut.SubtaskCount)

	approved := w.waitForApproval(ctx)

	if approved {
		queryState.CurrentStep = "completed"
		queryState.Progress = 100
		logger.Info("plan approved via signal", "subtaskCount", sOut.SubtaskCount)
		return &PlanningWorkflowOutput{
			Status: string(model.PlanningStatusApproved), SubtaskCount: sOut.SubtaskCount,
		}, nil
	}

	queryState.CurrentStep = "completed"
	queryState.Progress = 100
	logger.Info("plan rejected via signal")
	return &PlanningWorkflowOutput{
		Status: string(model.PlanningStatusRejected), SubtaskCount: sOut.SubtaskCount,
	}, nil
}
