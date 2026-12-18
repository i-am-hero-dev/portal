// Package model provides agent domain data structures.
package model

import (
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// ActionType represents the category of agent action being performed.
type ActionType string

const (
	ActionSuggestion      ActionType = "suggestion"
	ActionAnalysis        ActionType = "analysis"
	ActionContextRecovery ActionType = "context-recovery"
	ActionPlanning        ActionType = "planning"
	ActionStaleDetection  ActionType = "stale-detection"
)

// allActionTypes is the canonical list of valid action types.
var allActionTypes = []ActionType{ActionSuggestion, ActionAnalysis, ActionContextRecovery, ActionPlanning, ActionStaleDetection}

// validActionTypes is derived from allActionTypes so the two never diverge.
var validActionTypes = func() map[ActionType]bool {
	m := make(map[ActionType]bool, len(allActionTypes))
	for _, t := range allActionTypes {
		m[t] = true
	}
	return m
}()

// IsValidActionType reports whether t is a recognised action type.
func IsValidActionType(t ActionType) bool { return validActionTypes[t] }

// ActionStatus represents the execution state of an agent action.
type ActionStatus string

const (
	StatusRunning ActionStatus = "running"
	StatusSuccess ActionStatus = "success"
	StatusFailure ActionStatus = "failure"
)

// UserDecision represents how the user responded to a suggestion.
type UserDecision string

const (
	DecisionApproved  UserDecision = "approved"
	DecisionModified  UserDecision = "modified"
	DecisionDismissed UserDecision = "dismissed"
)

// allUserDecisions is the canonical list of valid user decisions.
var allUserDecisions = []UserDecision{DecisionApproved, DecisionModified, DecisionDismissed}

// validUserDecisions is derived from allUserDecisions so the two never diverge.
var validUserDecisions = func() map[UserDecision]bool {
	m := make(map[UserDecision]bool, len(allUserDecisions))
	for _, d := range allUserDecisions {
		m[d] = true
	}
	return m
}()

// IsValidUserDecision reports whether d is a recognised user decision.
func IsValidUserDecision(d UserDecision) bool { return validUserDecisions[d] }

// completionStatuses are the valid terminal states for an action.
var completionStatuses = map[ActionStatus]bool{
	StatusSuccess: true,
	StatusFailure: true,
}

// IsValidCompletionStatus reports whether s is a valid terminal action status.
func IsValidCompletionStatus(s ActionStatus) bool { return completionStatuses[s] }

// AgentAction represents a tracked AI agent operation. Stored in MongoDB
// (source of truth for audit trail) and synced to Neo4j as AgentAction
// node for graph visualization and provenance queries.
type AgentAction struct {
	ID           bson.ObjectID `bson:"_id,omitempty"                    json:"id"`
	TenantID     string        `bson:"tenantID"                         json:"tenantID"`
	ProjectID    bson.ObjectID `bson:"projectID"                        json:"projectID"`
	ActionType   ActionType    `bson:"actionType"                       json:"actionType"`
	AgentName    string        `bson:"agentName"                        json:"agentName"`
	StartedAt    time.Time     `bson:"startedAt"                        json:"startedAt"`
	CompletedAt  *time.Time    `bson:"completedAt,omitempty"            json:"completedAt,omitempty"`
	Status       ActionStatus  `bson:"status"                           json:"status"`
	Summary      string        `bson:"summary"                          json:"summary"`
	TriggerType  string        `bson:"triggerType"                      json:"triggerType"`
	TriggerID    string        `bson:"triggerID"                        json:"triggerID"`
	UserDecision UserDecision  `bson:"userDecision,omitempty"           json:"userDecision,omitempty"`
	DecisionAt   *time.Time    `bson:"decisionAt,omitempty"             json:"decisionAt,omitempty"`
	CreatedAt    time.Time     `bson:"createdAt"                        json:"createdAt"`
	UpdatedAt    time.Time     `bson:"updatedAt"                        json:"updatedAt"`
}

// ActionMetrics holds aggregate statistics for agent actions within a project.
// Derived from MongoDB aggregation pipeline; no additional infrastructure needed.
type ActionMetrics struct {
	TotalActions   int                `bson:"totalActions"   json:"totalActions"`
	SuccessCount   int                `bson:"successCount"   json:"successCount"`
	FailureCount   int                `bson:"failureCount"   json:"failureCount"`
	AcceptanceRate float64            `bson:"acceptanceRate" json:"acceptanceRate"`
	CountByType    map[ActionType]int `bson:"countByType"    json:"countByType"`
}
