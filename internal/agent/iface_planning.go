// Package agent — iface_planning.go contains planning-related interfaces and
// domain errors extracted from iface.go to keep files under the 255-line limit.
// These interfaces define the contracts for autonomous task planning: workflow
// run persistence, plan storage, tier checking, and the planning/review services.
package agent

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/errx"
)

// Planning domain errors.
var (
	ErrPlanningRunNotFound   = errx.NotFound("planning run not found")
	ErrPlanningAlreadyActive = errx.Conflict("planning already in progress for this task")
	ErrPlanningForbidden     = errx.Forbidden("autonomous planning requires Pro tier")
	ErrInvalidTaskID         = errx.Validation("invalid task ID format")
)

// PlanningRunStorage defines the persistence operations for planning workflow runs.
// Uses the planning_runs MongoDB collection. All methods use mg.WithTenant (not
// MustWithTenant) because they are called from both HTTP handlers and Temporal
// activities (which have no HTTP session).
type PlanningRunStorage interface {
	Create(ctx context.Context, run *model.PlanningRun) error
	FindByID(ctx context.Context, id bson.ObjectID) (*model.PlanningRun, error)
	// FindActiveByTaskID finds a non-terminal PlanningRun for a task.
	// Returns ErrPlanningRunNotFound if no active run exists.
	FindActiveByTaskID(ctx context.Context, taskID bson.ObjectID) (*model.PlanningRun, error)
	// FindLatestByTaskID returns the most recent PlanningRun for a task
	// regardless of status. Used as fallback when no active run exists.
	FindLatestByTaskID(ctx context.Context, taskID bson.ObjectID) (*model.PlanningRun, error)
	UpdateStatus(ctx context.Context, id bson.ObjectID, status model.PlanningStatus) error
	// UpdateWorkflowID sets the Temporal workflow run ID after workflow start.
	UpdateWorkflowID(ctx context.Context, id bson.ObjectID, workflowID string) error
	UpdateStatusWithError(ctx context.Context, id bson.ObjectID, status model.PlanningStatus, errMsg string) error
	// SetCompleted sets terminal status, subtask count, and completedAt timestamp.
	SetCompleted(ctx context.Context, id bson.ObjectID, status model.PlanningStatus, subtaskCount int) error
	EnsureIndexes(ctx context.Context) error
}

// PlanningService defines the business logic for autonomous task planning.
// Orchestrates tier checks, conflict detection, Temporal workflow dispatch,
// and event publishing for the planning workflow lifecycle.
type PlanningService interface {
	TriggerPlanning(ctx context.Context, input *model.PlanningTriggerInput) (*model.PlanningRun, error)
	GetPlanningStatus(ctx context.Context, taskID bson.ObjectID) (*model.PlanningRun, error)
}

// PlanReviewService handles the review, edit, approve, and reject flow
// for LLM-generated plans. On approval, creates real tasks linked to the
// parent task with dependency ordering preserved.
type PlanReviewService interface {
	GetPlanForReview(ctx context.Context, taskID bson.ObjectID) (*model.PlanReviewData, error)
	UpdateSubtask(ctx context.Context, planID bson.ObjectID, order int, update *model.SubtaskUpdate) error
	RemoveSubtask(ctx context.Context, planID bson.ObjectID, order int) error
	AddSubtask(ctx context.Context, planID bson.ObjectID, subtask *model.PlanSubtask) error
	ApprovePlan(ctx context.Context, planID bson.ObjectID) (*model.PlanApprovalResult, error)
	RejectPlan(ctx context.Context, planID bson.ObjectID) error
}

// TierChecker abstracts subscription tier validation for planning features.
// Implemented as an adapter around billing.Service so the agent domain does
// not depend directly on the billing package.
type TierChecker interface {
	CanUsePlanning(ctx context.Context) (bool, error)
}

// PlanStorage defines persistence operations for LLM-generated plans.
// Plans are stored in the planning_plans MongoDB collection for review
// before becoming real tasks on approval (Story 7-3).
type PlanStorage interface {
	SavePlan(ctx context.Context, plan *model.StoredPlan) error
	FindByPlanningRunID(ctx context.Context, runID bson.ObjectID) (*model.StoredPlan, error)
	UpdatePlan(ctx context.Context, id bson.ObjectID, plan *model.GeneratedPlan) error
	DeleteByPlanningRunID(ctx context.Context, runID bson.ObjectID) error
	EnsureIndexes(ctx context.Context) error
}
