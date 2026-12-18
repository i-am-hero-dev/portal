// Package model — planning_run.go defines the PlanningRun model for tracking
// autonomous planning workflow executions. Each PlanningRun corresponds to
// one Temporal workflow invocation that breaks a high-level task into subtasks.
// A task can have multiple PlanningRuns (e.g., first rejected, second approved),
// but only one can be active (non-terminal) at a time.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// PlanningStatus represents the lifecycle state of a planning workflow run.
// Transitions: queued → analyzing → generating → awaiting_approval → approved|rejected
// Any state can transition to "failed" on unrecoverable errors.
type PlanningStatus string

const (
	PlanningStatusQueued           PlanningStatus = "queued"
	PlanningStatusAnalyzing        PlanningStatus = "analyzing"
	PlanningStatusGenerating       PlanningStatus = "generating"
	PlanningStatusAwaitingApproval PlanningStatus = "awaiting_approval"
	PlanningStatusApproved         PlanningStatus = "approved"
	PlanningStatusRejected         PlanningStatus = "rejected"
	PlanningStatusFailed           PlanningStatus = "failed"
)

// allPlanningStatuses is the canonical list of valid planning statuses.
var allPlanningStatuses = []PlanningStatus{
	PlanningStatusQueued,
	PlanningStatusAnalyzing,
	PlanningStatusGenerating,
	PlanningStatusAwaitingApproval,
	PlanningStatusApproved,
	PlanningStatusRejected,
	PlanningStatusFailed,
}

// validPlanningStatuses is derived from allPlanningStatuses so the two never diverge.
var validPlanningStatuses = func() map[PlanningStatus]bool {
	m := make(map[PlanningStatus]bool, len(allPlanningStatuses))
	for _, s := range allPlanningStatuses {
		m[s] = true
	}
	return m
}()

// IsValidPlanningStatus reports whether s is a recognised planning status.
func IsValidPlanningStatus(s PlanningStatus) bool { return validPlanningStatuses[s] }

// terminalPlanningStatuses are statuses where the planning run has completed
// (successfully or not) and no further transitions are expected.
var terminalPlanningStatuses = map[PlanningStatus]bool{
	PlanningStatusApproved: true,
	PlanningStatusRejected: true,
	PlanningStatusFailed:   true,
}

// PlanningRun tracks a single autonomous planning workflow execution.
// Stored in the planning_runs MongoDB collection. Each run is linked to
// exactly one task and project, and references a Temporal workflow execution
// via WorkflowID for status correlation and debugging.
type PlanningRun struct {
	ID           bson.ObjectID  `bson:"_id,omitempty"            json:"id"`
	TenantID     string         `bson:"tenantID"                 json:"tenantID"`
	ProjectID    bson.ObjectID  `bson:"projectID"                json:"projectID"`
	TaskID       bson.ObjectID  `bson:"taskID"                   json:"taskID"`
	WorkflowID   string         `bson:"workflowID"               json:"workflowID"`
	Status       PlanningStatus `bson:"status"                   json:"status"`
	SubtaskCount int            `bson:"subtaskCount"              json:"subtaskCount"`
	ErrorMessage string         `bson:"errorMessage,omitempty"   json:"errorMessage,omitempty"`
	CreatedAt    time.Time      `bson:"createdAt"                json:"createdAt"`
	UpdatedAt    time.Time      `bson:"updatedAt"                json:"updatedAt"`
	CompletedAt  *time.Time     `bson:"completedAt,omitempty"    json:"completedAt,omitempty"`
}

// IsTerminal reports whether the planning run has reached a final state
// (approved, rejected, or failed) and no further transitions are expected.
func (r *PlanningRun) IsTerminal() bool {
	return terminalPlanningStatuses[r.Status]
}

// PlanningTriggerInput holds the data needed to initiate a planning workflow.
// AutoPlan indicates the request originated from the task creation toggle
// rather than an explicit "Plan This" button click.
type PlanningTriggerInput struct {
	TaskID    bson.ObjectID `json:"taskID"`
	ProjectID bson.ObjectID `json:"projectID"`
	AutoPlan  bool          `json:"autoPlan"`
}
