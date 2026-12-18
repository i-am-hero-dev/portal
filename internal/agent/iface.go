// Package agent provides agent action tracking, LLM task planning and stale
// task detection. Agent actions are the audit trail of every AI operation
// (planning runs, stale scans) so a user can see what an agent did and when.
package agent

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agent/model"
	"iamhero.dev/pkg/errx"
)

// Domain errors.
var (
	ErrActionNotFound          = errx.NotFound("agent action not found")
	ErrInvalidID               = errx.Validation("invalid agent action ID format")
	ErrInvalidProjectID        = errx.Validation("invalid project ID format")
	ErrAgentNameReq            = errx.Validation("agent name is required")
	ErrActionTypeReq           = errx.Validation("action type is required")
	ErrInvalidActionType       = errx.Validation("invalid action type")
	ErrInvalidDecision         = errx.Validation("invalid user decision")
	ErrDecisionRequiresSuccess = errx.Validation("user decisions can only be recorded on successfully completed actions")
	ErrTenantIDReq             = errx.Validation("tenant ID is required")
	ErrInvalidStatus           = errx.Validation("invalid completion status")
)

// StartInput holds the data needed to start a new agent action.
// TenantID is explicit (not pulled from context) so the service can be called
// safely from both HTTP handlers and Temporal activities.
type StartInput struct {
	TenantID    string
	ProjectID   string
	ActionType  model.ActionType
	AgentName   string
	TriggerType string
	TriggerID   string
}

// CompleteInput holds the data needed to complete an agent action.
type CompleteInput struct {
	TenantID string
	ID       string
	Status   model.ActionStatus
	Summary  string
}

// DecisionInput holds the data needed to record a user decision on an action.
type DecisionInput struct {
	TenantID string
	ID       string
	Decision model.UserDecision
}

// Service defines the agent action business logic.
type Service interface {
	StartAction(ctx context.Context, input *StartInput) (*model.AgentAction, error)
	CompleteAction(ctx context.Context, input *CompleteInput) (*model.AgentAction, error)
	RecordDecision(ctx context.Context, input *DecisionInput) (*model.AgentAction, error)
	GetMetrics(ctx context.Context, projectID string) (*model.ActionMetrics, error)
}

// StaleDetectionService detects tasks that have been stuck in the same status
// longer than configured thresholds. Runs as a daily Temporal cron job and
// provides an API for dashboard stale counts and snooze actions.
type StaleDetectionService interface {
	// DetectStale scans one project for stale tasks across all non-done statuses.
	DetectStale(ctx context.Context, tenantID, projectID string) (*model.StaleDetectionResult, error)
	// DetectStaleAllProjects scans all active projects across all tenants.
	DetectStaleAllProjects(ctx context.Context) ([]model.StaleDetectionResult, error)
	// ClearStaleFlag clears the staleness flag on a single task.
	ClearStaleFlag(ctx context.Context, taskID string) error
	// SnoozeTask clears stale flag and adds a synthetic StatusHistory entry
	// to prevent re-detection until the threshold passes again.
	SnoozeTask(ctx context.Context, taskID string) error
	// GetStaleCount returns the count of stale tasks in a project for dashboard badges.
	GetStaleCount(ctx context.Context, projectID string) (int, error)
	// ListStaleTasks returns stale task info for a project, sorted by staleness descending.
	ListStaleTasks(ctx context.Context, projectID string) ([]model.StaleTaskInfo, error)
}

// Storage defines the agent action persistence operations.
type Storage interface {
	Create(ctx context.Context, action *model.AgentAction) error
	FindByID(ctx context.Context, id bson.ObjectID) (*model.AgentAction, error)
	FindByProject(ctx context.Context, projectID bson.ObjectID) ([]*model.AgentAction, error)
	GetMetrics(ctx context.Context, projectID bson.ObjectID) (*model.ActionMetrics, error)
	UpdateStatus(ctx context.Context, action *model.AgentAction) error
	UpdateDecision(ctx context.Context, action *model.AgentAction) error
	EnsureIndexes(ctx context.Context) error
}
