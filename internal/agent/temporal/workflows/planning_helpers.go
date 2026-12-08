// Package workflows — planning_helpers.go contains helper methods for the
// PlanningWorkflow: status updates, signal handling, and failure handling.
package workflows

import (
	"fmt"
	"strings"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/workflow"

	"iamhero.dev/internal/agent/model"
)

// Activity name constants — duplicated here to avoid importing the activities
// package (which would create an import cycle: workflows → activities → workflows).
const (
	gatherContextActivity  = "agent.gather-planning-context"
	analyzeWithLLMActivity = "agent.analyze-with-llm"
	generateSubtasks       = "agent.generate-subtasks"
	updateStatusActivity   = "agent.update-planning-status"
	publishFailureActivity = "agent.publish-failure-event"

	// PlanApprovalSignalName is the Temporal signal name for plan approval/rejection.
	PlanApprovalSignalName = "plan_approval"
)

// planApprovalSignal is the Temporal signal payload for plan approval.
type planApprovalSignal struct {
	Approved   bool   `json:"approved"`
	ApprovedBy string `json:"approvedBy,omitempty"`
}

// statusUpdateInput mirrors activities.UpdatePlanningStatusInput.
type statusUpdateInput struct {
	PlanningRunID string               `json:"planningRunID"`
	Status        model.PlanningStatus `json:"status"`
	ErrorMessage  string               `json:"errorMessage,omitempty"`
	TenantID      string               `json:"tenantID"`
}

// failureEventInput mirrors activities.PublishFailureInput.
type failureEventInput struct {
	TenantID      string `json:"tenantID"`
	ProjectID     string `json:"projectID"`
	TaskID        string `json:"taskID"`
	PlanningRunID string `json:"planningRunID"`
	ErrorMessage  string `json:"errorMessage"`
	FailedStep    string `json:"failedStep"`
}

// updateStatus calls the UpdatePlanningStatus activity.
func (w *PlanningWorkflow) updateStatus(
	ctx workflow.Context, input PlanningWorkflowInput,
	status model.PlanningStatus, errMsg string,
) error {
	statusCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 1 * time.Second, BackoffCoefficient: 2.0, MaximumAttempts: 5,
		},
	})

	return workflow.ExecuteActivity(statusCtx, updateStatusActivity,
		statusUpdateInput{
			PlanningRunID: input.PlanningRunID, Status: status,
			ErrorMessage: errMsg, TenantID: input.TenantID,
		},
	).Get(ctx, nil)
}

// failWorkflow sets the PlanningRun status to failed, publishes a failure
// event, and returns an error output. Status/event failures are logged
// but do not override the original error.
func (w *PlanningWorkflow) failWorkflow(
	ctx workflow.Context, input PlanningWorkflowInput, originalErr error,
) (*PlanningWorkflowOutput, error) {
	logger := workflow.GetLogger(ctx)
	errMsg := classifyError(originalErr)

	if statusErr := w.updateStatus(ctx, input, model.PlanningStatusFailed, errMsg); statusErr != nil {
		logger.Error("failed to update status to failed", "error", statusErr.Error())
	}

	// Best-effort failure event publishing.
	w.publishFailureEvent(ctx, input, errMsg)

	return &PlanningWorkflowOutput{
		Status: string(model.PlanningStatusFailed), Error: errMsg,
	}, fmt.Errorf("planning workflow failed: %w", originalErr)
}

// publishFailureEvent publishes an agent.analysis.failed event via activity.
// Best-effort — failures are logged but don't block the workflow error return.
func (w *PlanningWorkflow) publishFailureEvent(ctx workflow.Context, input PlanningWorkflowInput, errMsg string) {
	logger := workflow.GetLogger(ctx)

	evtCtx := workflow.WithActivityOptions(ctx, workflow.ActivityOptions{
		StartToCloseTimeout: 10 * time.Second,
		RetryPolicy: &temporal.RetryPolicy{
			InitialInterval: 1 * time.Second, BackoffCoefficient: 2.0, MaximumAttempts: 3,
		},
	})

	if err := workflow.ExecuteActivity(evtCtx, publishFailureActivity,
		failureEventInput{
			TenantID: input.TenantID, ProjectID: input.ProjectID,
			TaskID: input.TaskID, PlanningRunID: input.PlanningRunID,
			ErrorMessage: errMsg, FailedStep: "planning",
		},
	).Get(ctx, nil); err != nil {
		logger.Warn("failed to publish failure event", "error", err.Error())
	}
}

// waitForApproval blocks on the plan_approval signal channel with a 24h
// auto-expiry timer. Returns true if approved, false if rejected or expired.
func (w *PlanningWorkflow) waitForApproval(ctx workflow.Context) bool {
	signalChan := workflow.GetSignalChannel(ctx, PlanApprovalSignalName)

	var approval planApprovalSignal
	timerCtx, timerCancel := workflow.WithCancel(ctx)
	autoExpiry := workflow.NewTimer(timerCtx, 24*time.Hour)

	sel := workflow.NewSelector(ctx)
	sel.AddReceive(signalChan, func(ch workflow.ReceiveChannel, _ bool) {
		ch.Receive(ctx, &approval)
		timerCancel()
	})
	sel.AddFuture(autoExpiry, func(_ workflow.Future) {
		approval = planApprovalSignal{Approved: false}
	})
	sel.Select(ctx)

	return approval.Approved
}

// classifyError maps internal errors to user-friendly messages.
func classifyError(err error) string {
	msg := err.Error()
	switch {
	case containsCI(msg, "LLM") || containsCI(msg, "timeout"):
		return "AI analysis timed out. You can re-trigger planning."
	case containsCI(msg, "gather context") || containsCI(msg, "knowledge graph"):
		return "Knowledge graph query failed. Please try again."
	case containsCI(msg, "not found"):
		return "Task was deleted during planning."
	case containsCI(msg, "store plan"):
		return "Failed to save the generated plan. Please try again."
	default:
		return "Planning failed unexpectedly. Please try again or create subtasks manually."
	}
}

// containsCI is a case-insensitive substring check for error classification.
func containsCI(s, substr string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(substr))
}
